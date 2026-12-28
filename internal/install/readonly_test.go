package install

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The profile, install root and Agent roots all belong to home(t). Verify the
// kernel actually denies both types of creation before testing the installer.
func expectReadOnlyFailure(t *testing.T, l Layout, dir string, req Request, exe string) {
	t.Helper()
	if dir == l.Home || !within(l.Home, dir) || l.checkDir(dir) != nil {
		t.Fatal("refusing to change access outside the temporary profile")
	}
	restore := denyCreation(t, dir)
	defer restore()
	if err := os.WriteFile(filepath.Join(dir, "probe-file"), nil, 0600); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("file creation was not denied: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "probe-dir"), 0700); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("directory creation was not denied: %v", err)
	}
	if _, err := l.run(t.Context(), req, nil, exe); !errors.Is(err, ErrIO) || exists(l.pending()) {
		t.Fatalf("expected a clean write failure: %v", err)
	}
}

func TestReadOnlyFirstInstall(t *testing.T) {
	l := home(t)
	must(t, os.MkdirAll(l.Base, 0700))
	req := Request{Action: "install", Confirm: confirm}
	exe := currentExe(t)
	expectReadOnlyFailure(t, l, l.Base, req, exe)
	files, err := os.ReadDir(l.Base)
	must(t, err)
	if len(files) != 0 || exists(l.Entry) {
		t.Fatal("a failed first install left files behind")
	}
	_, err = l.run(t.Context(), req, nil, exe)
	must(t, err)
	s, err := l.load()
	must(t, err)
	if s.ID == "" || !programMatches(l.Entry, s.Entry) || !programMatches(l.program(s.Version), s.Program) {
		t.Fatal("retry did not install a usable launcher and program")
	}
}

func TestReadOnlyAgentRoot(t *testing.T) {
	for _, action := range []string{"skills install", "skills repair"} {
		t.Run(action, func(t *testing.T) {
			l := home(t)
			initial := Request{Action: "install", Agents: []string{"codex"}, Confirm: confirm}
			req := Request{Action: action, Confirm: confirm}
			if action == "skills install" {
				req.Agents = []string{"workbuddy"}
			} else {
				initial.Agents = append(initial.Agents, "workbuddy")
			}
			_, err := l.run(t.Context(), initial, nil, currentExe(t))
			must(t, err)
			s, err := l.load()
			must(t, err)
			previous, err := os.ReadFile(l.record())
			must(t, err)
			exe := l.program(s.Version)
			root := l.Roots["workbuddy"].Dir
			foreign := filepath.Join(root, "自建", "SKILL.md")
			write(t, foreign, []byte("用户文件"))
			if action == "skills repair" {
				// Both hosts need repair. Codex switches first; the second,
				// read-only host must roll that first switch back as well.
				for name, h := range s.Hosts {
					must(t, os.Rename(filepath.Join(h.Root, "laicai-operations"), filepath.Join(l.Home, name+".old")))
				}
			}
			expectReadOnlyFailure(t, l, root, req, exe)
			after, err := os.ReadFile(l.record())
			must(t, err)
			if !bytes.Equal(after, previous) || !programMatches(l.Entry, s.Entry) || !programMatches(exe, s.Program) {
				t.Fatal("failed Agent transaction changed active installation")
			}
			for name, h := range l.Roots {
				for _, skill := range []string{"laicai-shared", "laicai-operations"} {
					want := s.Hosts[name].Files[skill]
					if action == "skills repair" && skill == "laicai-operations" {
						want = nil
					}
					if !matches(filepath.Join(h.Dir, skill), want) {
						t.Fatalf("%s/%s was not restored", name, skill)
					}
				}
			}
			_, err = l.run(t.Context(), req, nil, exe)
			must(t, err)
			retried, err := l.load()
			must(t, err)
			if len(retried.Hosts) != 2 || exists(l.pending()) {
				t.Fatal("retry did not commit both hosts")
			}
			for _, h := range retried.Hosts {
				for name, files := range h.Files {
					if !matches(filepath.Join(h.Root, name), files) {
						t.Fatal("retry left Skill files inconsistent with state")
					}
				}
			}
			data, err := os.ReadFile(foreign)
			must(t, err)
			if string(data) != "用户文件" {
				t.Fatal("unmanaged Skill changed")
			}
		})
	}
}
