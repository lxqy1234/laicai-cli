package desktop

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

// Opt-in only, on an isolated runner with an unlocked personal store. The
// random service name never overlaps dev or online. Parent and child share
// only this non-secret test name, not credentials or mock state.
func TestNativeVaultRoundTrip(t *testing.T) {
	if os.Getenv("LAICAI_NATIVE_VAULT_TEST") != "1" {
		t.Skip("requires isolated native credential service")
	}
	nativeRoundTrip(t, false)
}

func nativeRoundTrip(t *testing.T, temporary bool) {
	t.Helper()
	keyring.MockRestore()
	t.Cleanup(keyring.MockInit)
	name := os.Getenv("LAICAI_TEST_VAULT_CHILD")
	child := name != ""
	if !child {
		name = "lc.vault." + rand.Text()
	} else if !regexp.MustCompile(`^lc\.vault\.[A-Z2-7]{26,64}$`).MatchString(name) {
		t.Fatal("not an isolated test service")
	}
	v := scopedVault(name)
	if _, err := v.backend(); err != nil {
		t.Fatal(err)
	}
	if temporaryVault(v) != temporary {
		t.Fatal("wrong storage backend; a fallback is not a native pass")
	}

	input := testLogin()
	input.Account = "合成 用户 <验证>"
	input.Gateway = strings.Repeat(`\`, 1024)
	if temporary {
		input.ExpiresAt = time.Now().UTC().Add(5 * time.Minute)
	}

	if child {
		p, err := v.load(pending)
		if err != nil || p == nil || p.Account != input.Account || p.Token != input.Token || p.Gateway != input.Gateway {
			t.Fatal("isolated child did not receive the expected staged credential")
		}
		if runtime.GOOS == "linux" && !temporary {
			// The repository's 2.0.x provider must still recognize the same
			// service, attributes and serialized data. This is deliberately
			// restricted to the time-bounded isolated child process.
			legacy, err := keyring.Get(name, pending)
			if err != nil || !strings.Contains(legacy, input.Token) || strings.Contains(legacy, input.Gateway) {
				t.Fatal("older Linux provider could not read the personal item")
			}
			if keyring.Set(name, pending, legacy) != nil {
				t.Fatal("older Linux provider could not update the test item")
			}
			p, err = v.load(pending)
			if err != nil || p == nil || p.Token != input.Token || p.Gateway != input.Gateway {
				t.Fatal("legacy Linux grant was not restored")
			}
		}
		p.Activation = ""
		if err := v.save(current, p); err != nil {
			t.Fatal(err)
		}
		p.Gateway = strings.Repeat(`"`, 1024)
		if err := v.save(current, p); err != nil {
			t.Fatal(err)
		}
		if err := v.remove(pending); err != nil {
			t.Fatal(err)
		}
		return
	}

	// Check all slots before any mutation. Cleanup is tied to this single
	// random namespace and remains armed even if the subprocess fails.
	checkEmpty := func() {
		t.Helper()
		b, err := v.backend()
		if err != nil {
			t.Fatal(err)
		}
		store, err := b.open()
		if err != nil {
			t.Fatal("could not verify native cleanup")
		}
		defer store.close()
		for _, slot := range []string{current, current + ".gateway", pending, pending + ".gateway"} {
			if _, err := store.get(slot); !errors.Is(err, keyring.ErrNotFound) {
				t.Fatal("test service was not empty")
			}
		}
	}
	checkEmpty()
	t.Cleanup(func() {
		for _, slot := range []string{pending, current} {
			if err := v.remove(slot); err != nil {
				t.Error("test credential cleanup failed", err)
			}
		}
		checkEmpty()
	})
	if err := prepareVault(v, false); err != nil {
		t.Fatal(err)
	}
	if err := v.save(pending, &input); err != nil {
		t.Fatal(err)
	}
	other := scopedVault("lc.vault." + rand.Text())
	if got, err := other.load(pending); err != nil || got != nil {
		t.Fatal("test service isolation failed")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal("test executable unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "LAICAI_TEST_VAULT_CHILD="+name)
	if err := cmd.Run(); err != nil {
		t.Fatal("credential process could not promote the synthetic grant", err)
	}
	if p, err := v.load(pending); err != nil || p != nil {
		t.Fatal("pending slot not removed by child")
	}
	got, err := v.load(current)
	if err != nil || got == nil || got.Gateway != strings.Repeat(`"`, 1024) || got.Token != input.Token ||
		!got.ExpiresAt.Equal(input.ExpiresAt) {
		t.Fatal("update or expiry changed across processes")
	}

	if runtime.GOOS == "windows" {
		// Exercise the real Windows provider, not only serialized Go JSON.
		edge := nativeItems{name}
		raw := strings.Repeat("x", windowsBlobLimit)
		if err := writeVerified(edge, current, raw, time.Time{}); err != nil {
			t.Fatal("2560-byte WinCred boundary rejected", err)
		}
		if err := writeVerified(edge, current, raw+"x", time.Time{}); err != keyringCapacity {
			t.Fatal("2561-byte WinCred item not rejected")
		}
		if back, err := edge.get(current); err != nil || back != raw {
			t.Fatal("oversized write changed the old WinCred item")
		}
	}
	if err := v.remove(current); err != nil {
		t.Fatal(err)
	}
	checkEmpty()
}
