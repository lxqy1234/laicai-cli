package host

import (
	"os"
	"path/filepath"
	"runtime"
)

// InstallBase locates the per-user installation, independently of the current
// executable or PATH. Discovery must not create the directory.
func InstallBase() (string, error) {
	if runtime.GOOS == "windows" {
		local := os.Getenv("LOCALAPPDATA")
		if !filepath.IsAbs(local) {
			return "", os.ErrInvalid
		}
		return filepath.Join(local, "Laicai"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", os.ErrInvalid
	}
	return filepath.Join(home, ".laicai"), nil
}
