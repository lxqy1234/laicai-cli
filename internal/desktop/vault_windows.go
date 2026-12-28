package desktop

import (
	"errors"

	"golang.org/x/sys/windows"
)

func platformBackend(namespace string) (vaultBackend, error) {
	backend := nativeBackend(namespace)
	backend.byteLimit = windowsBlobLimit
	return backend, nil
}

func platformVaultError(err error) error {
	switch {
	case errors.Is(err, windows.ERROR_NO_SUCH_LOGON_SESSION), errors.Is(err, windows.ERROR_NOT_LOGGED_ON):
		return keyringMissing
	case errors.Is(err, windows.ERROR_ACCESS_DISABLED_BY_POLICY), errors.Is(err, windows.ERROR_LOGON_NOT_GRANTED):
		return keyringLocked
	case errors.Is(err, windows.ERROR_TIMEOUT), errors.Is(err, windows.WAIT_TIMEOUT), errors.Is(err, windows.ERROR_SEM_TIMEOUT):
		return keyringTimeout
	default:
		return storageError
	}
}
