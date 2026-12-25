//go:build !windows

package install

import (
	"os"
	"syscall"
)

func linked(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
func syncDir(path string) {
	if f, err := os.Open(path); err == nil {
		_ = f.Sync()
		_ = f.Close()
	}
}
func dispatch(path string) (int, error) {
	return 1, syscall.Exec(path, os.Args, os.Environ())
}
