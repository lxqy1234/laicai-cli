//go:build !windows && !linux

package desktop

import (
	"errors"
	"os/exec"
	"runtime"
)

func platformBackend(namespace string) (vaultBackend, error) {
	return nativeBackend(namespace), nil
}

func platformVaultError(err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return keyringMissing
	}
	// go-keyring invokes /usr/bin/security on macOS. Its failed subprocess
	// exposes only the low byte of OSStatus, not a reliable error message.
	var failed *exec.ExitError
	if runtime.GOOS == "darwin" && errors.As(err, &failed) {
		switch failed.ExitCode() {
		case -25291 & 255, -25307 & 255: // errSecNotAvailable / NoDefaultKeychain
			return keyringMissing
		case -25293 & 255, -25308 & 255, -25315 & 255, -128 & 255:
			return keyringLocked
		}
	}
	return storageError
}
