package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHostDiscoveryDoesNotCreateOrOverwriteDirectories(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PATH", home)
	if PathStatus() != "not_on_path" {
		t.Fatal("empty PATH was reported as connected")
	}
	initial := Inspect("", nil)
	if len(initial) != 2 || initial[0].State != "absent" || initial[1].State != "absent" {
		t.Fatal(initial)
	}
	if dirs, err := os.ReadDir(home); err != nil || len(dirs) != 0 {
		t.Fatal("unexpected write")
	}
	wb := filepath.Join(home, ".workbuddy", "skills")
	if err := os.MkdirAll(filepath.Join(wb, "Laicai-CLI"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "skills"), []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	checked := Inspect("", []string{"laicai-shared"})
	if checked[0].State != "directory" || len(checked[0].Legacy) != 1 || checked[0].Legacy[0] != "Laicai-CLI" || checked[1].State != "not_directory" {
		t.Fatal(checked)
	}
}
