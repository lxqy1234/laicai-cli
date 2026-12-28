package desktop

import (
	"crypto/rand"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
	"golang.org/x/sys/unix"
)

func TestLinuxSessionScopes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, err := kernelSession("first")
	if err != nil {
		t.Fatal(err)
	}
	b, err := kernelSession("second")
	if err != nil || a.prefix == b.prefix {
		t.Fatal("service namespaces collide")
	}
	t.Setenv("HOME", t.TempDir())
	c, err := kernelSession("first")
	if err != nil || a.prefix == c.prefix {
		t.Fatal("isolated environments share a session")
	}
	for _, err := range []error{unix.EPERM, unix.EACCES, unix.ENOSYS, unix.EDQUOT} {
		if missingKey(err) {
			t.Fatal("a denied keyctl operation was treated as signed out")
		}
	}
}

func TestNativeLinuxSessionRoundTrip(t *testing.T) {
	if os.Getenv("LAICAI_NATIVE_SESSION_TEST") != "1" {
		t.Skip("requires a Linux user keyring")
	}
	if os.Getenv("LAICAI_TEST_VAULT_CHILD") == "" {
		t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/tmp/lc-missing-"+rand.Text())
		t.Setenv("HOME", t.TempDir())
	}
	// The Unix worker has its own tests. A successful process fallback must
	// never count as evidence for the real Linux keyring.
	k, err := kernelSession("lc-test." + rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.active(); err != nil {
		t.Fatal("native user keyring unavailable")
	}
	nativeRoundTrip(t, true)
}

func TestNativeLinuxSessionExpiryAndPermissions(t *testing.T) {
	if os.Getenv("LAICAI_NATIVE_SESSION_TEST") != "1" {
		t.Skip("requires a Linux user keyring")
	}
	t.Setenv("HOME", t.TempDir())
	s, err := kernelSession("laicai.vault-test." + rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	const slot = "ttl"
	defer func() {
		if err := s.remove(slot); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			t.Error("TTL test item cleanup failed")
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	if err := s.set(slot, rand.Text(), deadline); err != nil {
		t.Fatal(err)
	}
	id, err := s.lookup(slot)
	if err != nil {
		t.Fatal("session item was not available before expiry")
	}
	desc, err := unix.KeyctlString(unix.KEYCTL_DESCRIBE, id)
	fields := strings.SplitN(desc, ";", 5)
	if err != nil || len(fields) != 5 || fields[0] != "user" || fields[1] != strconv.Itoa(os.Geteuid()) {
		t.Fatal("session item not owned by current user")
	}
	mask, err := strconv.ParseUint(fields[3], 16, 32)
	if err != nil || mask != ownerOnly {
		t.Fatal("session key has non-owner permissions")
	}
	// The signed expiry is independently checked by load. Here we wait for
	// the kernel's whole-second deadline, not an application clock override.
	<-time.After(time.Until(deadline) + time.Second)
	if _, err := s.get(slot); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatal("expired kernel credential was still readable")
	}
}
