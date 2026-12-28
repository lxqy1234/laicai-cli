package install

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/lxqy1234/laicai-cli/internal/host"
	"github.com/lxqy1234/laicai-cli/internal/release"
)

var (
	ErrConflict    = errors.New("目录已有自建文件、链接或本地改动，请先保留并移出冲突项")
	ErrState       = errors.New("安装记录或路径异常。请按 GitHub 安装指南用 npx 预检，不会覆盖其他文件。")
	ErrIO          = errors.New("无法完成写入，请检查权限、可用空间、跨卷目录和文件占用")
	ErrBusy        = errors.New("安装或更新正在进行，或相关文件被占用。请等操作结束后再试。")
	ErrUnmanaged   = errors.New("请先按 GitHub 安装指南用 npx 安装，再通过已安装的 laicai-cli 运行此命令")
	ErrInterrupted = errors.New("上次安装中断。请运行 laicai-cli skills repair，或按安装指南在原 npx 包地址后仅加 --recover 恢复，完成后重新预检。")
	ErrNoRecovery  = errors.New("没有待恢复的安装事务，未执行安装。请重新预检。")
)

type Layout struct {
	Home, Base, Bin, Entry, Name string
	Roots                        map[string]host.Root
}

func Locations() (Layout, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		if runtime.GOOS == "windows" {
			return Layout{}, fmt.Errorf("%w USERPROFILE 应为当前用户的绝对目录。", ErrState)
		}
		return Layout{}, fmt.Errorf("%w HOME 应为当前用户的绝对目录。", ErrState)
	}
	base, err := host.InstallBase()
	if err != nil {
		return Layout{}, fmt.Errorf("%w LOCALAPPDATA 应为当前用户的绝对目录。", ErrState)
	}
	l := Layout{Home: home, Base: base, Bin: filepath.Join(home, ".local", "bin"),
		Name: "laicai-cli", Roots: map[string]host.Root{}}
	if runtime.GOOS == "windows" {
		l.Bin = filepath.Join(l.Base, "bin")
		l.Name += ".exe"
	}
	l.Entry = filepath.Join(l.Bin, l.Name)
	for _, root := range host.Roots() {
		l.Roots[root.Agent] = root
	}
	return l, nil
}

func (l Layout) program(v string) string { return filepath.Join(l.Base, "versions", v, l.Name) }
func (l Layout) record() string          { return filepath.Join(l.Base, "state.json") }
func (l Layout) pending() string         { return filepath.Join(l.Base, "transaction.json") }

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// Reject junctions/symlinks even above a destination. Do not create an
// accidental second copy of a Skill in another client's discovery root.
func (l Layout) checkDir(dir string) error {
	if !filepath.IsAbs(dir) || within(filepath.Join(l.Home, ".laicai-bi"), dir) {
		return ErrState
	}
	for path := filepath.Clean(dir); ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err == nil && (!info.IsDir() || linked(info)) {
			return ErrConflict
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return ErrIO
		}
		if path == l.Home || path == filepath.Dir(path) {
			return nil
		}
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, os.ErrNotExist)
}

func fileInfo(path string, max int64) (release.File, error) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || linked(fi) || fi.Size() > max {
		return release.File{}, ErrConflict
	}
	f, err := os.Open(path)
	if fileBusy(err) {
		return release.File{}, ErrBusy
	}
	if err != nil {
		return release.File{}, ErrIO
	}
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, io.LimitReader(f, max+1))
	if fileBusy(err) {
		return release.File{}, ErrBusy
	}
	if err != nil || n != fi.Size() {
		return release.File{}, ErrIO
	}
	return release.File{Size: n, SHA256: hex.EncodeToString(sum.Sum(nil))}, nil
}

func writeFile(path string, r io.Reader, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return ErrIO
	}
	_, err = io.Copy(f, r)
	if err == nil {
		err = f.Sync()
	}
	if ce := f.Close(); err != nil || ce != nil {
		return ErrIO
	}
	return nil
}

// Windows cannot rename or remove the source while this handle is open.
// End its lifetime here, not at the end of the surrounding transaction.
func copyProgram(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return ErrIO
	}
	writeErr := writeFile(dst, in, mode)
	if closeErr := in.Close(); writeErr != nil || closeErr != nil {
		return ErrIO
	}
	return nil
}

func saveJSON(path string, v any) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".state-*")
	if err != nil {
		return ErrIO
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(v)
	if err == nil {
		err = f.Sync()
	}
	if ce := f.Close(); err != nil || ce != nil || os.Rename(f.Name(), path) != nil {
		return ErrIO
	}
	syncDir(filepath.Dir(path))
	return nil
}

func readJSON(path string, v any) error {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || linked(fi) || fi.Size() > 2<<20 {
		return ErrState
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, v) != nil {
		return ErrState
	}
	return nil
}

// nil denotes no directory; a present but empty directory still belongs to
// someone. Keys are relative to one Skill, never absolute file destinations.
type tree map[string]string
type inventory map[string]tree

func (b Bundle) inventory() inventory {
	out := inventory{}
	for path, data := range b.Documents {
		name, file, _ := strings.Cut(path, "/")
		if out[name] == nil {
			out[name] = tree{}
		}
		sum := sha256.Sum256(data)
		out[name][file] = hex.EncodeToString(sum[:])
	}
	return out
}

// Only read known files. A foreign script, config or extra empty directory is
// a conflict, not something to archive, execute, or import as a credential.
func snapshot(dir string, expected tree) (tree, error) {
	if !exists(dir) {
		return nil, nil
	}
	if expected == nil {
		return nil, ErrConflict
	}
	t := tree{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return ErrIO
		}
		fi, err := d.Info()
		if err != nil || linked(fi) {
			return ErrConflict
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return ErrConflict
		}
		key := filepath.ToSlash(rel)
		if fi.IsDir() {
			if key == "." {
				return nil
			}
			for file := range expected {
				if strings.HasPrefix(file, key+"/") {
					// Keep an empty managed directory in the recovery snapshot
					// if its last document was missing at repair time.
					t[key+"/"] = "directory"
					return nil
				}
			}
			return ErrConflict
		}
		if expected[key] == "" {
			return ErrConflict
		}
		limit := int64(4 << 20)
		if key == "laicai-cli" || key == "laicai-cli.exe" {
			limit = 256 << 20
		}
		f, err := fileInfo(path, limit)
		if err != nil {
			return err
		}
		if f.SHA256 != expected[key] {
			return ErrConflict
		}
		t[key] = f.SHA256
		for prefix := filepath.Dir(rel); prefix != "."; prefix = filepath.Dir(prefix) {
			delete(t, filepath.ToSlash(prefix)+"/")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

func equal(a, b tree) bool { return (a == nil) == (b == nil) && maps.Equal(a, b) }

// Original four/eight-file bundles for 1.3.2 and 1.4.0, not executable code.
// The bytes include the actual protocol version and base URL, not just a name.
//
//go:embed legacy.json
var fingerprints []byte

const lockName = ".laicai-cli-update.lock"

var lockFormat = regexp.MustCompile(`^client=(?:sh|ps1)\r?\npid=[0-9]{1,12}\r?\nts=[0-9TZ:.+-]{1,42}\r?\n$`)

func legacy(dir string) (tree, string, error) {
	if !exists(dir) {
		return nil, "", nil
	}
	conflict := fmt.Errorf("%w：%s（仅自动迁移已核对的原版 1.3.2 / 1.4.0 四或八文件包）", ErrConflict, filepath.Base(dir))
	info, err := os.Lstat(dir)
	if err != nil || linked(info) || !info.IsDir() {
		return nil, "", conflict
	}
	var known map[string]map[string]tree
	if json.Unmarshal(fingerprints, &known) != nil {
		return nil, "", ErrPackage
	}
	lock := filepath.Join(dir, lockName)
	var lockDigest string
	if exists(lock) {
		f, err := fileInfo(lock, 128)
		if errors.Is(err, ErrBusy) {
			return nil, "", ErrBusy
		}
		if err != nil {
			return nil, "", conflict
		}
		data, err := os.ReadFile(lock)
		if fileBusy(err) {
			return nil, "", ErrBusy
		}
		if err != nil || len(data) > 0 && !lockFormat.Match(data) {
			return nil, "", conflict
		}
		lockDigest = f.SHA256
	}
	for v, formats := range known {
		for _, expected := range formats {
			if lockDigest != "" {
				expected[lockName] = lockDigest
			}
			if matches(dir, expected) {
				return expected, v, nil
			}
		}
	}
	return nil, "", conflict
}
