//go:build !windows

package install

import (
	"os"
	"testing"
)

func denyCreation(t *testing.T, dir string) func() {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("requires an unprivileged user; root can bypass mode bits")
	}
	info, err := os.Stat(dir)
	must(t, err)
	mode := info.Mode().Perm()
	must(t, os.Chmod(dir, mode&^0222))
	return func() { must(t, os.Chmod(dir, mode)) }
}
