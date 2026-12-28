package desktop

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestLinuxRejectsRemoteSessionBus(t *testing.T) {
	for _, address := range []string{
		"tcp:host=localhost,port=9999", "unix:path=relative",
		"unix:path=/safe;tcp:host=localhost", "unix:abstract=x,path=/other", "unix:path=/bad%00path",
	} {
		if _, err := sessionSocket(address); err == nil {
			t.Fatal("accepted a non-local or ambiguous bus")
		}
	}
	for address, path := range map[string]string{
		"unix:path=/tmp/test%20dir/bus,guid=123": "/tmp/test dir/bus",
		"unix:abstract=test":                     "@test",
		"":                                       fmt.Sprintf("/run/user/%d/bus", os.Geteuid()),
	} {
		if got, err := sessionSocket(address); err != nil || got != path {
			t.Fatal("unexpected local bus path")
		}
	}
}

type propertyFixture struct {
	dbus.BusObject
	locked bool
}

func (f propertyFixture) GetProperty(string) (dbus.Variant, error) {
	return dbus.MakeVariant(f.locked), nil
}

func TestLinuxServiceFailuresNeverExposeDBusMessages(t *testing.T) {
	for name, want := range map[string]error{
		"org.freedesktop.Secret.Error.IsLocked":   keyringLocked,
		"org.freedesktop.DBus.Error.AccessDenied": keyringLocked,
		"org.freedesktop.DBus.Error.Timeout":      keyringTimeout,
		"org.freedesktop.DBus.Error.NoReply":      keyringTimeout,
		"org.freedesktop.DBus.Error.Failed":       storageError,
	} {
		e := dbus.Error{Name: name, Body: []any{"confidential native diagnostics"}}
		if vaultError(e) != want {
			t.Fatal("unexpected service error", name)
		}
	}
	for _, kind := range []string{"Collection", "Item"} {
		if checkUnlocked(propertyFixture{locked: true}, kind) != keyringLocked ||
			checkUnlocked(propertyFixture{}, kind) != nil {
			t.Fatal("the CLI must not attempt to unlock a collection or item")
		}
	}
}

func TestLinuxNoSecureStorageStopsBeforeGrant(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/tmp/lc-missing-"+rand.Text())
	t.Setenv("HOME", filepath.Join(t.TempDir(), "absent"))
	v := scopedVault("laicai.vault-test." + rand.Text())
	if _, err := v.load(pending); err != sessionUnavailable || prepareVault(v, false) != sessionUnavailable || v.remove(current) != sessionUnavailable {
		t.Fatal("missing session support did not block auth status/login/logout")
	}
}

func TestLinuxSessionBusDeadline(t *testing.T) {
	dir, err := os.MkdirTemp("", "lc-bus-")
	if err != nil {
		t.Fatal("cannot open synthetic bus directory")
	}
	defer os.Remove(dir)
	path := filepath.Join(dir, "bus")
	sock, err := net.Listen("unix", path)
	if errors.Is(err, os.ErrPermission) {
		t.Skip("Unix sockets disabled; stalled bus is untested")
	}
	if err != nil {
		t.Fatal("cannot create synthetic bus")
	}
	defer sock.Close()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+dbus.EscapeBusAddressValue(path))
	// An idle Unix listener accepts the kernel connection, never responds to
	// authentication and never sees an application credential.
	start := time.Now()
	items, err := openSecrets("laicai.vault-test."+rand.Text(), 150*time.Millisecond)
	if items != nil {
		items.close()
		t.Fatal("accepted a stalled service")
	}
	if vaultError(err) != keyringTimeout || time.Since(start) > 3*time.Second {
		t.Fatal("stalled bus was not bounded and reported as a timeout")
	}
}
