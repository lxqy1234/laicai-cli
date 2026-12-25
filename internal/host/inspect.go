// Package host inspects directory entries only. It does not load Skill bodies or credentials.
package host

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

type Target struct {
	Agent    string   `json:"agent"`
	Root     string   `json:"root"`
	State    string   `json:"state"`
	Legacy   []string `json:"legacy"`
	Existing []string `json:"existing"`
}

func pathState(path string) string {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "absent"
	case err != nil:
		return "unavailable"
	case !info.IsDir():
		return "not_directory"
	default:
		return "directory"
	}
}

type Root struct{ Agent, Dir, Label string }

// Roots is shared by discovery and the installer. Don't install into both
// a generic and a native discovery directory for the same client.
func Roots() []Root {
	home, _ := os.UserHomeDir()
	codex, display := filepath.Join(home, ".codex"), "~/.codex/skills"
	if custom := os.Getenv("CODEX_HOME"); custom != "" {
		codex, display = custom, "$CODEX_HOME/skills"
	}
	return []Root{
		{"workbuddy", filepath.Join(home, ".workbuddy", "skills"), "~/.workbuddy/skills"},
		{"codex", filepath.Join(codex, "skills"), display},
	}
}

// Inspect reports the configured native roots, not whether a GUI loaded a Skill.
// Locations are displayed with home aliases instead of account-specific path names.
func Inspect(agent string, names []string) []Target {
	var result []Target
	for _, r := range Roots() {
		if agent != "" && r.Agent != agent {
			continue
		}
		t := Target{Agent: r.Agent, Root: r.Label, State: "unavailable", Legacy: []string{}, Existing: []string{}}
		if filepath.IsAbs(r.Dir) {
			t.State = pathState(r.Dir)
		}
		if t.State == "directory" {
			for _, name := range []string{"laicai-bi", "Laicai-CLI"} {
				if pathState(filepath.Join(r.Dir, name)) != "absent" {
					t.Legacy = append(t.Legacy, name)
				}
			}
			for _, name := range names {
				if pathState(filepath.Join(r.Dir, name)) != "absent" {
					t.Existing = append(t.Existing, name)
				}
			}
		}
		result = append(result, t)
	}
	return result
}

func PathStatus(stable ...string) string {
	path, err := exec.LookPath("laicai-cli")
	if err != nil {
		return "not_on_path"
	}
	exe, err := os.Executable()
	if err != nil {
		return "unknown"
	}
	a, errA := os.Stat(exe)
	b, errB := os.Stat(path)
	if errA != nil || errB != nil {
		return "unknown"
	}
	if os.SameFile(a, b) {
		return "current"
	}
	if len(stable) == 1 && stable[0] != "" {
		if entry, err := os.Stat(stable[0]); err == nil && os.SameFile(entry, b) {
			return "current"
		}
	}
	return "different_binary"
}
