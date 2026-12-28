package desktop

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lxqy1234/laicai-cli/internal/host"
)

func isolateInstallation(t *testing.T, dir string) string {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("LOCALAPPDATA", filepath.Join(dir, "AppData", "Local"))
	base, err := host.InstallBase()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(base), 0700); err != nil {
		t.Fatal(err)
	}
	return base
}

func TestInstallationInstanceSharedByProcessesAndIsolatedByUser(t *testing.T) {
	const child = "LAICAI_TEST_INSTANCE_CHILD"
	if home := os.Getenv(child); home != "" {
		// This subprocess only reopens the synthetic installation made below.
		isolateInstallation(t, home)
		if id := installationInstance(); id == "" || id != os.Getenv("LAICAI_TEST_INSTANCE_WANT") {
			t.Fatal("another process did not read the same instance")
		}
		return
	}
	home := filepath.Join(t.TempDir(), "用户 甲")
	base := isolateInstallation(t, home)
	const count = 16
	ids := make(chan string, count)
	for range count {
		go func() { ids <- installationInstance() }()
	}
	first := <-ids
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(first)
	if err != nil || len(decoded) != instanceBytes {
		t.Fatal("expected a random installation label")
	}
	for i := 1; i < count; i++ {
		if <-ids != first {
			t.Fatal("concurrent requests observed different installation labels")
		}
	}
	files, err := os.ReadDir(base)
	if err != nil || len(files) != 1 || files[0].Name() != "instance-"+environment+".id" {
		t.Fatal("unexpected files in the installation directory")
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInstallationInstanceSharedByProcessesAndIsolatedByUser$")
	cmd.Env = append(os.Environ(), child+"="+home, "LAICAI_TEST_INSTANCE_WANT="+first)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	isolateInstallation(t, filepath.Join(t.TempDir(), "用户 乙"))
	if other := installationInstance(); other == "" || other == first {
		t.Fatal("different users shared an installation label")
	}
	isolateInstallation(t, home)
	if installationInstance() != first {
		t.Fatal("switching users replaced an installation")
	}
	if err := os.Rename(base, base+".old"); err != nil {
		t.Fatal(err)
	}
	if rebuilt := installationInstance(); rebuilt == "" || rebuilt == first {
		t.Fatal("rebuilding a clean installation reused its label")
	}
}

func TestInstallationInstanceNeverFollowsDirectoryLinks(t *testing.T) {
	for _, parent := range []bool{true, false} {
		base := isolateInstallation(t, filepath.Join(t.TempDir(), "测试用户"))
		link := base
		if parent {
			link = filepath.Dir(base)
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
		}
		target := t.TempDir()
		if err := os.Symlink(target, link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skip("symlink creation unavailable")
			}
			t.Fatal(err)
		}
		if installationInstance() != "" {
			t.Fatal("followed a directory link")
		}
		if files, err := os.ReadDir(target); err != nil || len(files) != 0 {
			t.Fatal("wrote through a linked user or installation directory")
		}
	}
}

func TestInstallationInstanceLeavesForeignAndBrokenFilesUntouched(t *testing.T) {
	for _, tc := range []string{"directory", "truncated", "foreign", "empty-id", "symlink", "public", "read-only"} {
		t.Run(tc, func(t *testing.T) {
			base := isolateInstallation(t, t.TempDir())
			if err := os.MkdirAll(base, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(base, "instance-"+environment+".id")
			payload := []byte(instanceMark + "1234567890abcdef")
			var err error
			switch tc {
			case "directory":
				err = os.Mkdir(path, 0700)
			case "truncated":
				err = os.WriteFile(path, []byte("foreign"), 0600)
			case "foreign":
				payload[0] = '!'
				err = os.WriteFile(path, payload, 0600)
			case "empty-id":
				err = os.WriteFile(path, append([]byte(instanceMark), make([]byte, instanceBytes)...), 0600)
			case "symlink":
				target := filepath.Join(t.TempDir(), "other")
				if err := os.WriteFile(target, payload, 0600); err != nil {
					t.Fatal(err)
				}
				err = os.Symlink(target, path)
				if err != nil && runtime.GOOS == "windows" {
					t.Skip("symlink creation unavailable")
				}
			case "public":
				if runtime.GOOS == "windows" {
					t.Skip("Windows uses profile ACLs, not Unix mode bits")
				}
				if err := os.WriteFile(path, payload, 0600); err != nil {
					t.Fatal(err)
				}
				err = os.Chmod(path, 0644)
			case "read-only":
				if runtime.GOOS == "windows" || os.Geteuid() == 0 {
					t.Skip("requires Unix user mode enforcement")
				}
				err = os.Chmod(base, 0500)
				t.Cleanup(func() { _ = os.Chmod(base, 0700) })
			}
			if err != nil {
				t.Fatal(err)
			}
			before, _ := os.Lstat(path)
			if installationInstance() != "" {
				t.Fatal("should omit an unavailable instance")
			}
			after, _ := os.Lstat(path)
			if before == nil && after != nil || before != nil && (after == nil || !os.SameFile(before, after) || before.Size() != after.Size()) {
				t.Fatal("changed a preexisting path")
			}
		})
	}
}
