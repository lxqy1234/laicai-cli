package host

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestInstallBaseIsPerUserAbsoluteAndReadOnly(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "测试 用户")
	local := filepath.Join(home, "AppData", "Local")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", local)
	key, want := "HOME", filepath.Join(home, ".laicai")
	if runtime.GOOS == "windows" {
		key, want = "LOCALAPPDATA", filepath.Join(local, "Laicai")
	}
	if got, err := InstallBase(); err != nil || got != want {
		t.Fatal("installer and runtime must agree on the user's base")
	}
	for _, bad := range []string{"", "relative"} {
		t.Setenv(key, bad)
		if path, err := InstallBase(); path != "" || err == nil {
			t.Error("accepted missing or relative user directory")
		}
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatal("discovery must not create an installation")
	}
}
