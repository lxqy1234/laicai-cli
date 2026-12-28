package desktop

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

// Existing protocol and browser tests call New() as well as systemVault{}.
// The dedicated native tests use scopedVault with a random, isolated namespace.
func init() { MockKeyring() }

// Fixture for constructing a mismatched legacy slot in recovery_test.go.
func storeItem(slot string, value any) error {
	raw, err := encodeItem(value, 0)
	if err != nil {
		return err
	}
	return writeVerified(nativeItems{service}, slot, raw, time.Time{})
}

func TestVaultLimitsCheckBothSlotsBeforeWriting(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	backend := nativeBackend("synthetic")
	backend.byteLimit = windowsBlobLimit
	v := systemVault{choose: func() (vaultBackend, error) { return backend, nil }}
	c := testLogin()
	c.Account = "中文 空格<>&"
	c.DeviceAudit = "v2"
	c.DeviceKey = strings.Repeat("x", 43)
	c.Gateway = strings.Repeat(`\`, 1024)
	personal := c
	personal.Gateway = ""
	raw, err := encodeItem(personal, 0)
	if err != nil {
		t.Fatal(err)
	}
	c.Account += strings.Repeat("X", windowsBlobLimit-len(raw))
	if err := v.save(pending, &c); err != nil {
		t.Fatal(err)
	}
	raw, err = keyring.Get("synthetic", pending)
	if err != nil || len(raw) != 2560 {
		t.Fatal("boundary case did not exercise 2560 UTF-8 bytes")
	}
	oversized := c
	oversized.Account += "x"
	oversized.Gateway = strings.Repeat("g", 128)
	if err := v.save(pending, &oversized); err != keyringCapacity {
		t.Fatal("expected explicit 2561-byte rejection")
	}
	got, err := v.load(pending)
	if err != nil || got == nil || got.Account != c.Account || got.Gateway != c.Gateway {
		t.Fatal("capacity failure overwrote the previous pair")
	}
}

func TestVaultNeverReflectsNativeFailures(t *testing.T) {
	t.Cleanup(keyring.MockInit)
	for _, tc := range []struct {
		input, expected error
	}{
		{errors.New("private-failure-detail"), storageError},
		{context.DeadlineExceeded, keyringTimeout},
		{os.ErrPermission, keyringLocked},
		{keyring.ErrSetDataTooBig, keyringCapacity},
		{keyringMissing, keyringMissing},
	} {
		keyring.MockInitWithError(tc.input)
		v := systemVault{}
		c := testLogin()
		_, loadErr := v.load(pending)
		for _, err := range []error{loadErr, v.save(pending, &c), v.remove(pending)} {
			if err != tc.expected || strings.Contains(err.Error(), "private-failure-detail") {
				t.Fatal("storage failure leaked or lost its recovery code")
			}
		}
	}
}

func TestVaultTemporaryIsBoundedAndDoesNotSwitchStores(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	backend := nativeBackend("temporary")
	backend.temporary = true
	decisions := 0
	v := systemVault{choose: sync.OnceValues(func() (vaultBackend, error) {
		decisions++
		return backend, nil
	})}
	if decisions != 0 || prepareVault(v, false) != nil || !temporaryVault(v) {
		t.Fatal("temporary storage must be lazy and preflighted")
	}
	if names, err := keyring.ListUsers("temporary"); err != nil || len(names) != 0 {
		t.Fatal("storage probe retained a marker")
	}
	now := time.Now()
	if !validSessionExpiry(now.Add(15*time.Minute), now) ||
		validSessionExpiry(now.Add(15*time.Minute+time.Nanosecond), now) ||
		validSessionExpiry(now, now) {
		t.Fatal("short session boundary")
	}
	c := testLogin()
	if err := v.save(pending, &c); err != invalidPair {
		t.Fatal("a long-lived grant was accepted into session memory")
	}
	c.ExpiresAt = now.Add(time.Minute)
	if err := v.save(pending, &c); err != nil {
		t.Fatal(err)
	}
	if other, err := (systemVault{}).load(pending); err != nil || other != nil {
		t.Fatal("temporary login entered the ordinary store")
	}
	if got, err := v.load(pending); err != nil || got == nil || !got.ExpiresAt.Equal(c.ExpiresAt) {
		t.Fatal("short session was lost or extended")
	}
	keyring.MockInitWithError(os.ErrPermission)
	if _, err := v.load(pending); err != keyringLocked || decisions != 1 {
		t.Fatal("a storage failure must not switch stores during a command")
	}
	if err := prepareVault(v, false); err != sessionUnavailable {
		t.Fatal("a disabled keyring must fail before device-code authorization")
	}
}

func TestVaultSelectionFailureDoesNotWriteOrFallBack(t *testing.T) {
	for _, err := range []error{keyringLocked, keyringTimeout, storageError, sessionUnavailable} {
		v := systemVault{choose: func() (vaultBackend, error) { return vaultBackend{}, err }}
		c := testLogin()
		if _, got := v.load(pending); got != err || prepareVault(v, false) != err ||
			v.save(pending, &c) != err || v.remove(current) != err || temporaryVault(v) {
			t.Fatal("storage failure mistaken for a missing credential")
		}
	}
}

func TestExpiredTemporarySlotsDoNotTrapLoginOrLogout(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "LOCALAPPDATA", "XDG_CACHE_HOME"} {
		t.Setenv(key, home)
	}
	const name = "expiry-boundary"
	t.Cleanup(keyring.MockInit)
	normal := nativeBackend(name)
	short := normal
	short.temporary = true
	seed := systemVault{choose: func() (vaultBackend, error) { return normal, nil }}
	v := systemVault{choose: func() (vaultBackend, error) { return short, nil }}
	c := Client{store: v}
	for _, tc := range []struct {
		slot      string
		remaining time.Duration
		missing   string
	}{
		{pending, -time.Millisecond, ""},
		{current, -time.Second, "gateway"},
		{pending, 500 * time.Millisecond, "gateway"},
		{current, time.Minute, "personal"},
	} {
		keyring.MockInit()
		expired := testLogin()
		expired.ExpiresAt = time.Now().Add(tc.remaining)
		if tc.slot == current {
			expired.Activation = ""
		}
		if err := seed.save(tc.slot, &expired); err != nil {
			t.Fatal(err)
		}
		switch tc.missing {
		case "gateway":
			if keyring.Delete(name, tc.slot+".gateway") != nil {
				t.Fatal("fixture")
			}
		case "personal":
			if keyring.Delete(name, tc.slot) != nil {
				t.Fatal("fixture")
			}
		}
		status, err := c.Status()
		if err != nil || status.Status != "not_connected" || !status.Temporary {
			t.Fatal("expired slot prevented status", err)
		}
		if before, _ := keyring.ListUsers(name); len(before) == 0 {
			t.Fatal("passive read removed an item without the auth lock")
		}
		if err := prepareVault(v, false); err != nil {
			t.Fatal("expired slot blocked re-login", err)
		}
		if after, _ := keyring.ListUsers(name); len(after) > 0 {
			t.Fatal("stale personal or gateway item left after preflight")
		}
		expired.ExpiresAt = time.Now().Add(-time.Millisecond)
		if err := seed.save(tc.slot, &expired); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Logout(context.Background(), false); err != nil {
			t.Fatal("logout attempted to reuse an expired grant", err)
		}
		if after, _ := keyring.ListUsers(name); len(after) > 0 {
			t.Fatal("logout left expired records")
		}
	}
}
