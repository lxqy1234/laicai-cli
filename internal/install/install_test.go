package install

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/gofrs/flock"
	"github.com/lxqy1234/laicai-cli/internal/release"
	"github.com/lxqy1234/laicai-cli/internal/version"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == InspectArg {
		b, err := LocalBundle()
		if err != nil || json.NewEncoder(os.Stdout).Encode(b) != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func home(t *testing.T) Layout {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "模拟 门店")
	must(t, os.Mkdir(dir, 0700))
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("LOCALAPPDATA", filepath.Join(dir, "AppData", "Local"))
	t.Setenv("CODEX_HOME", filepath.Join(dir, "独立 Codex"))
	l, err := Locations()
	must(t, err)
	t.Setenv("PATH", l.Bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return l
}

func confirm(Plan) bool              { return true }
func currentExe(t *testing.T) string { path, err := os.Executable(); must(t, err); return path }
func write(t *testing.T, p string, b []byte) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(p), 0700))
	must(t, os.WriteFile(p, b, 0600))
}

func oldBundle(t *testing.T, root, name, format string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	var pinned map[string]map[string]tree
	must(t, json.Unmarshal(fingerprints, &pinned))
	// Use the real legacy file inventory with inert synthetic bodies.
	// Never depend on a sibling repository or ship old credential scripts.
	original := fingerprints
	t.Cleanup(func() { fingerprints = original })
	for file := range pinned["1.4.0"][format] {
		data := []byte("test fixture: " + file)
		sum := sha256.Sum256(data)
		pinned["1.4.0"][format][file] = hex.EncodeToString(sum[:])
		write(t, filepath.Join(dir, file), data)
	}
	var err error
	fingerprints, err = json.Marshal(pinned)
	must(t, err)
	return dir
}

func TestInstallMigrateRepairAndProtect(t *testing.T) {
	for _, format := range []string{"4", "8"} {
		t.Run(format, func(t *testing.T) {
			l := home(t)
			root := l.Roots["workbuddy"].Dir
			old := oldBundle(t, root, "laicai-bi", format)
			credentialDir := filepath.Join(l.Home, ".laicai-bi")
			// A directory in place of a credential file must not matter to migration.
			must(t, os.MkdirAll(filepath.Join(credentialDir, "credentials"), 0700))
			req := Request{Action: "install", Agents: []string{"workbuddy", "codex"}, Preview: true}
			run := func() (Plan, error) { return l.run(t.Context(), req, nil, currentExe(t)) }
			p, err := run()
			must(t, err)
			if exists(l.Base) || exists(l.Entry) || len(p.Legacy) != 1 {
				t.Fatal("preview wrote files or missed old client")
			}
			req.Preview = false
			req.Confirm = confirm
			if _, err = run(); !errors.Is(err, ErrMigration) {
				t.Fatal(err)
			}
			req.Migrate = true
			req.Confirm = func(Plan) bool { return false }
			if _, err = run(); !errors.Is(err, ErrConfirm) || exists(l.Base) || !exists(old) {
				t.Fatal("cancel was not read-only")
			}
			req.Confirm = confirm
			p, err = run()
			must(t, err)
			if p.PathStatus != "current" || p.SkillsStatus != "pending_new_session" || exists(old) || !exists(filepath.Join(credentialDir, "credentials")) {
				t.Fatal(p)
			}
			_, v, err := legacy(filepath.Join(p.Backup, "workbuddy", "laicai-bi"))
			if err != nil || v != "1.4.0" {
				t.Fatalf("backup: %v %s", err, v)
			}
			for _, a := range p.Hosts {
				dir := l.Roots[a].Dir
				for _, rel := range []string{"laicai-shared/SKILL.md", "laicai-operations/SKILL.md", "laicai-operations/references/metrics.md"} {
					fi, err := os.Lstat(filepath.Join(dir, rel))
					must(t, err)
					if runtime.GOOS != "windows" && fi.Mode().Perm() != 0600 {
						t.Fatal(fi.Mode())
					}
				}
				if exists(filepath.Join(dir, "laicai-labor")) {
					t.Error("unreleased Skill was installed")
				}
			}
			repair := func() error {
				_, err := l.run(t.Context(), Request{Action: "skills repair", Confirm: confirm}, nil, l.program(version.CLI))
				return err
			}
			doc := filepath.Join(root, "laicai-operations", "references", "metrics.md")
			must(t, os.Remove(doc))
			must(t, repair())
			if !exists(doc) {
				t.Fatal("repair missed reference")
			}
			write(t, doc, []byte("本机改动"))
			if err = repair(); !errors.Is(err, ErrConflict) {
				t.Fatal(err)
			}
			data, err := os.ReadFile(doc)
			if err != nil || string(data) != "本机改动" {
				t.Fatal("user edit lost")
			}
		})
	}
}

func TestNoOverwriteOrTraversal(t *testing.T) {
	for _, reason := range []string{"unknown", "edited", "extra", "symlink", "unmanaged", "duplicate", "entry", "generic"} {
		t.Run(reason, func(t *testing.T) {
			l := home(t)
			root := l.Roots["workbuddy"].Dir
			name := filepath.Join(root, "Laicai-CLI", "SKILL.md")
			switch reason {
			case "unknown":
				write(t, name, []byte("自建"))
			case "edited":
				oldBundle(t, root, "Laicai-CLI", "4")
				write(t, name, []byte("version: 1.4.0\n自建"))
			case "extra":
				oldBundle(t, root, "Laicai-CLI", "4")
				write(t, filepath.Join(root, "Laicai-CLI", "extra"), []byte("x"))
			case "symlink":
				if runtime.GOOS == "windows" {
					t.Skip("requires privilege")
				}
				must(t, os.MkdirAll(root, 0700))
				must(t, os.Symlink(t.TempDir(), filepath.Join(root, "laicai-shared")))
			case "entry":
				write(t, l.Entry, []byte("unrelated"))
			case "unmanaged":
				must(t, os.MkdirAll(filepath.Join(root, "laicai-shared"), 0700))
			case "generic":
				write(t, filepath.Join(l.Home, ".agents", "skills", "laicai-shared", "SKILL.md"), []byte("x"))
			case "duplicate":
				l.Roots["codex"] = l.Roots["workbuddy"]
			}
			_, err := l.run(t.Context(), Request{Action: "install", Migrate: true, Agents: []string{"workbuddy", "codex"}, Confirm: confirm}, nil, currentExe(t))
			if !errors.Is(err, ErrConflict) || exists(l.record()) {
				t.Errorf("unexpected result: %v", err)
			}
		})
	}
}

func TestConcurrentInstallerAndLegacyLock(t *testing.T) {
	l := home(t)
	old := oldBundle(t, l.Roots["workbuddy"].Dir, "laicai-bi", "4")
	path := filepath.Join(old, lockName)
	write(t, path, []byte("client=sh\npid=123\nts=456789\n"))
	apply := func() error {
		_, err := l.run(t.Context(), Request{Action: "install", Agents: []string{"workbuddy"}, Migrate: true, Confirm: confirm}, nil, currentExe(t))
		return err
	}
	unlock, err := l.lock()
	must(t, err)
	if err = apply(); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	unlock()
	lock := flock.New(path)
	ok, err := lock.TryLock()
	if !ok || err != nil {
		t.Fatal("test lock not held")
	}
	if err = apply(); err == nil || !exists(old) || exists(l.Entry) {
		t.Fatal("moved busy 1.x")
	}
	must(t, lock.Unlock())
	if runtime.GOOS != "windows" {
		must(t, apply())
	}
}

type failedSource struct {
	offer   release.Offer
	fetches int
	offline bool
}

func (f *failedSource) Check(context.Context) (release.Offer, error) { return f.offer, nil }
func (f *failedSource) Download(_ context.Context, _ release.Offer, dst *os.File) error {
	f.fetches++
	if f.offline {
		return errors.New("offline")
	}
	_, err := dst.WriteString("bad")
	return err
}
