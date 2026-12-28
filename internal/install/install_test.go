package install

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
				must(t, os.MkdirAll(root, 0700))
				link := filepath.Join(root, "laicai-shared")
				if runtime.GOOS == "windows" {
					// A directory junction needs neither Developer Mode nor
					// symlink privilege. Only fixed names reach cmd.exe.
					must(t, os.Mkdir(filepath.Join(root, "other"), 0700))
					cmd := exec.CommandContext(t.Context(), "cmd.exe", "/d", "/c", "mklink", "/J", "laicai-shared", "other")
					cmd.Dir = root
					must(t, cmd.Run())
				} else {
					must(t, os.Symlink(t.TempDir(), link))
				}
				if !errors.Is(l.checkDir(link), ErrConflict) {
					t.Fatal("a linked installation target was treated as a directory")
				}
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
	if err = apply(); !errors.Is(err, ErrBusy) || !exists(old) || exists(l.Entry) {
		t.Fatalf("busy 1.x was not preserved as busy: %v", err)
	}
	must(t, lock.Unlock())
	must(t, apply())
	if exists(old) || !exists(l.Entry) {
		t.Fatal("did not migrate after the legacy writer released its lock")
	}
}

func TestRacingInstallersCannotCommitTheSamePlanTwice(t *testing.T) {
	l := home(t)
	exe := currentExe(t)
	// Both readers saw an empty installation before either writer took the lock.
	wait := make(chan struct{})
	ready := make(chan struct{}, 2)
	results := make(chan error, 2)
	req := Request{Action: "install", Agents: []string{"codex"}, Confirm: func(Plan) bool {
		ready <- struct{}{}
		<-wait
		return true
	}}
	for range 2 {
		go func() {
			_, err := l.run(t.Context(), req, nil, exe)
			results <- err
		}()
	}
	for range 2 {
		select {
		case <-ready:
		case err := <-results:
			close(wait)
			<-results
			t.Fatalf("unexpected preflight failure: %v", err)
		}
	}
	close(wait)
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, ErrBusy) || b == nil && errors.Is(a, ErrBusy)) {
		t.Fatalf("wanted exactly one commit and one busy response: %v, %v", a, b)
	}
	s, err := l.load()
	must(t, err)
	if s.ID == "" || exists(l.pending()) || !programMatches(l.Entry, s.Entry) || !programMatches(l.program(s.Version), s.Program) {
		t.Fatal("racing installers left a partial activation")
	}
}

func TestUserPathRequirements(t *testing.T) {
	l := home(t)
	if !filepath.IsAbs(l.Entry) || !within(l.Home, l.Entry) || l.Roots["codex"].Dir != filepath.Join(os.Getenv("CODEX_HOME"), "skills") {
		t.Fatal("ignored the custom user directory")
	}
	keys := []string{"HOME"}
	if runtime.GOOS == "windows" {
		keys = []string{"USERPROFILE", "LOCALAPPDATA"}
	}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			for _, invalid := range []string{"", "relative user dir"} {
				t.Setenv(key, invalid)
				if _, err := Locations(); !errors.Is(err, ErrState) || !strings.Contains(err.Error(), key) {
					t.Fatalf("missing path guidance: %v", err)
				}
			}
		})
	}
	if runtime.GOOS != "windows" {
		t.Run("XDG_CONFIG_HOME", func(t *testing.T) {
			// Switching Linux desktop or SSH profiles must not split the
			// launcher, installation state or already managed agent list.
			a := filepath.Join(l.Home, "配置 A")
			b := filepath.Join(l.Home, "配置 B")
			t.Setenv("XDG_CONFIG_HOME", a)
			first, err := Locations()
			must(t, err)
			req := Request{Action: "install", Agents: []string{"codex"}, Confirm: confirm}
			_, err = first.run(t.Context(), req, nil, currentExe(t))
			must(t, err)
			old, err := first.load()
			must(t, err)
			t.Setenv("XDG_CONFIG_HOME", b)
			second, err := Locations()
			must(t, err)
			p, err := second.run(t.Context(), Request{Action: "install", Preview: true}, nil, currentExe(t))
			must(t, err)
			s, err := second.load()
			must(t, err)
			if second.Base != filepath.Join(l.Home, ".laicai") || second.Entry != filepath.Join(l.Home, ".local", "bin", l.Name) ||
				first.record() != second.record() || s.ID != old.ID || s.ID == "" || p.Previous != old.Version ||
				len(p.Hosts) != 1 || p.Hosts[0] != "codex" || exists(a) || exists(b) {
				t.Fatal("changing XDG_CONFIG_HOME moved or split the managed installation")
			}
		})
	}
}

// This exercises both Windows sharing-violation paths: after copying the
// launcher, stage must move a new version or remove an already installed one.
func TestLauncherCopyReleasesSourceBeforeMoveAndRemoval(t *testing.T) {
	for _, reuse := range []bool{false, true} {
		l := home(t)
		id := strings.Repeat("3", 24)
		source := filepath.Join(l.work(id), l.Name)
		const sample = "inert program"
		write(t, source, []byte(sample))
		if reuse {
			write(t, l.program(version.CLI), []byte(sample))
		}
		file, err := fileInfo(source, 1024)
		must(t, err)
		next := State{Program: file}
		changes, err := l.stage(id, Bundle{Version: version.CLI}, nil, &next, nil)
		must(t, err)
		if exists(source) || !programMatches(l.stagePath(id, 0), file) || changes[0].Slot != "entry" ||
			reuse && len(changes) != 1 || !reuse && (len(changes) != 2 || changes[1].Slot != "program") {
			t.Fatal("staging did not finish after the launcher copy")
		}
	}
}

func TestRepeatInstallPreservesRunningFiles(t *testing.T) {
	l := home(t)
	req := Request{Action: "install", Agents: []string{"codex"}, Confirm: confirm}
	_, err := l.run(t.Context(), req, nil, currentExe(t))
	must(t, err)
	for _, path := range []string{l.Entry, l.program(version.CLI)} {
		file, err := os.Open(path)
		must(t, err)
		defer file.Close()
		before, err := file.Stat()
		must(t, err)
		_, err = l.run(t.Context(), req, nil, currentExe(t))
		must(t, err)
		after, err := os.Stat(path)
		must(t, err)
		if !os.SameFile(before, after) || exists(l.pending()) {
			t.Fatal("reinstall replaced an active executable")
		}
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
