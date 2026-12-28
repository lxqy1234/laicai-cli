package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/zalando/go-keyring"
	"golang.org/x/sys/unix"
)

// "user" keys live in kernel memory. Restrict the key itself to its UID, not
// the group, other users or any process that merely possesses its keyring.
const ownerOnly = 0x003f0000 // KEY_USR_ALL

type sessionItems struct{ prefix string }

func kernelSession(namespace string) (sessionItems, error) {
	home, err := os.UserHomeDir()
	var dir, mount unix.Stat_t
	if err != nil || !filepath.IsAbs(home) || unix.Stat(home, &dir) != nil ||
		dir.Uid != uint32(os.Geteuid()) || dir.Mode&unix.S_IFMT != unix.S_IFDIR ||
		unix.Stat("/proc/self/ns/mnt", &mount) != nil {
		return sessionItems{}, sessionUnavailable
	}
	// Avoid sharing a temporary session across a rebuilt terminal, a different
	// HOME or a container with the same numeric UID. No account in key names.
	return sessionItems{fmt.Sprintf("%s.tmp.%x.%x.%x.", namespace, mount.Ino, dir.Dev, dir.Ino)}, nil
}

func missingKey(err error) bool {
	return errors.Is(err, unix.ENOKEY) || errors.Is(err, unix.EKEYEXPIRED) || errors.Is(err, unix.EKEYREVOKED)
}

func (s sessionItems) lookup(slot string) (int, error) {
	id, err := unix.KeyctlSearch(unix.KEY_SPEC_USER_KEYRING, "user", s.prefix+slot, 0)
	switch {
	case missingKey(err):
		return 0, keyring.ErrNotFound
	case errors.Is(err, unix.EPERM), errors.Is(err, unix.ENOSYS):
		return 0, noKernel
	case err != nil:
		return 0, sessionUnavailable
	}
	return id, nil
}

func (s sessionItems) active() (bool, error) {
	for _, slot := range []string{pending, current} {
		if _, err := s.lookup(slot); err == nil {
			return true, nil
		} else if err != keyring.ErrNotFound {
			return false, err
		}
	}
	return false, nil
}

func (s sessionItems) get(slot string) (string, error) {
	id, err := s.lookup(slot)
	if err != nil {
		return "", err
	}
	buf := make([]byte, sessionItemLimit)
	defer clear(buf)
	n, err := unix.KeyctlBuffer(unix.KEYCTL_READ, id, buf, 0)
	if missingKey(err) {
		return "", keyring.ErrNotFound
	}
	if err != nil || n <= 0 || n > len(buf) {
		return "", sessionUnavailable
	}
	return string(buf[:n]), nil
}

func (s sessionItems) set(slot, raw string, expires time.Time) error {
	// First stage in the private process keyring. If we crash before setting
	// the deadline, the key dies with this process. LINK atomically replaces
	// the previous user-ring link only after permissions and TTL are in force.
	staging, err := unix.KeyctlGetKeyringID(unix.KEY_SPEC_PROCESS_KEYRING, true)
	if err != nil {
		return sessionUnavailable
	}
	buf := []byte(raw)
	defer clear(buf)
	id, err := unix.AddKey("user", s.prefix+slot, buf, staging)
	if err != nil {
		return sessionUnavailable
	}
	defer unix.KeyctlInt(unix.KEYCTL_UNLINK, id, staging, 0, 0)
	if unix.KeyctlSetperm(id, ownerOnly) != nil {
		return sessionUnavailable
	}
	now := time.Now()
	if !validSessionExpiry(expires, now) {
		return sessionUnavailable
	}
	// A zero timeout disables expiry. Round up and still enforce the exact
	// signed expiry on every load, including during the last partial second.
	seconds := int((expires.Sub(now) + time.Second - 1) / time.Second)
	if _, err := unix.KeyctlInt(unix.KEYCTL_SET_TIMEOUT, id, seconds, 0, 0); err != nil {
		return sessionUnavailable
	}
	if _, err := unix.KeyctlInt(unix.KEYCTL_LINK, id, unix.KEY_SPEC_USER_KEYRING, 0, 0); err != nil {
		return sessionUnavailable
	}
	return nil
}

func (s sessionItems) remove(slot string) error {
	id, err := s.lookup(slot)
	if err != nil {
		return err
	}
	if _, err := unix.KeyctlInt(unix.KEYCTL_REVOKE, id, 0, 0, 0); err != nil && !missingKey(err) {
		return sessionUnavailable
	}
	if _, err := unix.KeyctlInt(unix.KEYCTL_UNLINK, id, unix.KEY_SPEC_USER_KEYRING, 0, 0); err != nil && !missingKey(err) {
		return sessionUnavailable
	}
	return nil
}

func (sessionItems) close() {}
