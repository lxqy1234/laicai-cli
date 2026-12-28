package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

func TestConflictingOrExpiredActivationPreservesOriginal(t *testing.T) {
	for _, tc := range []struct {
		status          int
		code, result    string
		preservePending bool
	}{
		{409, "CLI_PAIR_CONFLICT", "CLI_PAIR_CONFLICT", false},
		{410, "CLI_PAIR_EXPIRED", "PAIR_EXPIRED", false},
		{503, "AI_SHARE_CIRCUIT_OPEN", "AI_SHARE_CIRCUIT_OPEN", true},
		{403, "", "ACCESS_UNCONFIRMED", true},
	} {
		t.Run(tc.result, func(t *testing.T) {
			p := testLogin()
			old := p
			old.GrantID = "10000000-0000-4000-8000-000000000009"
			old.Token = strings.Repeat("b", 64)
			old.Activation = ""
			c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-BI-Share-Token") != p.Token {
					t.Error("attempted replacement with the wrong token")
				}
				if tc.status == 410 && r.URL.Path == "/openapi/ai-share/schema" {
					w.WriteHeader(401)
					fmt.Fprint(w, `{"error":{"code":"SHARE_INVALID"}}`)
					return
				}
				if r.URL.Path != "/openapi/ai-share/activate" {
					t.Error("unexpected operation")
				}
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, `{"error":{"code":"%s"}}`, tc.code)
			})
			if err := c.store.save(current, &old); err != nil {
				t.Fatal(err)
			}
			msg := message{Kind: "issue", credential: p}
			_, err := c.accept(context.Background(), msg, &old)
			assertProblem(t, err, "PAIR_INVALID")
			msg.SourceGrantID = old.GrantID
			_, err = c.accept(context.Background(), msg, &old)
			assertProblem(t, err, tc.result)
			prior, err := c.store.load(current)
			if err != nil || prior == nil || prior.Token != old.Token {
				t.Fatal("previous login lost")
			}
			staged, err := c.store.load(pending)
			if err != nil || (staged != nil) != tc.preservePending {
				t.Fatal("incorrect retry state")
			}
		})
	}
}

func TestVaultSeparatesGatewayAndSupportsExplicitLocalReset(t *testing.T) {
	c := clientForTest(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	ctx := context.Background()
	login := testLogin()
	login.DeviceAudit, login.DeviceKey = "v2", testDeviceKey(t)
	for _, slot := range []string{pending, current} {
		if slot == current {
			login.Activation = ""
		}
		if err := c.store.save(slot, &login); err != nil {
			t.Fatal(err)
		}
		user, err := keyring.Get(service, slot)
		if err != nil || strings.Contains(user, login.Gateway) || !strings.Contains(user, login.Token) ||
			!strings.Contains(user, login.DeviceKey) {
			t.Fatal("invalid personal slot")
		}
		key, err := keyring.Get(service, slot+".gateway")
		if err != nil || !strings.Contains(key, login.Gateway) || strings.Contains(key, login.Token) ||
			strings.Contains(key, login.DeviceKey) {
			t.Fatal("invalid gateway slot")
		}
	}
	if err := storeItem(pending+".gateway", gatewayItem{"10000000-0000-4000-8000-000000000003", login.Gateway}); err != nil {
		t.Fatal(err)
	}
	_, err := c.Login(ctx, false, &bytes.Buffer{})
	assertProblem(t, err, "KEYRING_UNAVAILABLE")
	_, err = c.Logout(ctx, false)
	assertProblem(t, err, "KEYRING_UNAVAILABLE")
	if _, err := c.Logout(ctx, true); err != nil {
		t.Fatal(err)
	}
	for _, slot := range []string{pending, current, pending + ".gateway", current + ".gateway"} {
		if _, err := keyring.Get(service, slot); !errors.Is(err, keyring.ErrNotFound) {
			t.Fatal("session item retained")
		}
	}
}

func TestSerializedGatewayFitsWindowsCredentialLimit(t *testing.T) {
	// The system vault uses UTF-8 JSON. Exercise all printable bytes that
	// JSON encoders may expand, at the maximum supported key length.
	const maxBlob = 2560
	keyring.MockInit()
	defer keyring.MockInit()
	v := systemVault{}
	var sizes []int
	for _, ch := range []string{"&", "<", ">", "\"", "\\"} {
		login := testLogin()
		login.Gateway = strings.Repeat(ch, 1024)
		if err := v.save(pending, &login); err != nil {
			t.Fatal(err)
		}
		key, err := keyring.Get(service, pending+".gateway")
		if err != nil || len(key) > maxBlob {
			t.Fatalf("gateway item: %d bytes; Windows limit: %d", len(key), maxBlob)
		}
		sizes = append(sizes, len(key))
		loaded, err := v.load(pending)
		if err != nil || loaded == nil || loaded.Gateway != login.Gateway || loaded.Account != login.Account {
			t.Fatal("gateway or account did not round-trip")
		}
	}
	t.Logf("gateway item sizes: %v bytes", sizes)
}

func TestOnlineDiagnosisDoesNotConflateGatewayAndUserAccess(t *testing.T) {
	for _, tc := range []struct {
		name, expected string
		denyPing       bool
	}{
		{"gateway", "GATEWAY_DENIED", true},
		{"directory", "SCHEMA_DENIED", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/openapi/ai-share/ping" {
					if r.Header.Get("X-BI-Share-Token") != "" {
						t.Error("sent personal credential in ping")
					}
					if !tc.denyPing {
						fmt.Fprint(w, `{"ok":true,"enabled":true}`)
						return
					}
				} else if r.URL.Path != "/openapi/ai-share/schema" || tc.denyPing {
					t.Error("unexpected probe")
				}
				w.WriteHeader(403)
				fmt.Fprint(w, `{"error":{"code":"FORBIDDEN"}}`)
			})
			login := testLogin()
			login.Activation = ""
			if err := c.store.save(current, &login); err != nil {
				t.Fatal(err)
			}
			_, err := c.WhoAmI(context.Background(), true)
			assertProblem(t, err, tc.expected)
			if a, err := c.store.load(current); err != nil || a == nil || a.Token != login.Token {
				t.Fatal("diagnosis changed the saved login")
			}
		})
	}
}

func TestDiagnoseAmbiguousActivationOnlyProbesGateway(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{200, "ACTIVATION_PENDING"},
		{403, "PENDING_GATEWAY_DENIED"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			login := testLogin()
			var probes atomic.Int32
			c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/openapi/ai-share/ping" || r.Method != "GET" ||
					r.Header.Get("X-BI-Share-Token") != "" || r.Header.Get("X-BI-CLI-Proof") != "" ||
					r.Header.Get("Authorization") != "Bearer "+login.Gateway {
					t.Error("unexpected operation or credential during diagnosis")
				}
				probes.Add(1)
				w.WriteHeader(tc.status)
				fmt.Fprint(w, `{"ok":true,"enabled":true}`)
			})
			if err := c.store.save(pending, &login); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			_, err := c.WhoAmI(ctx, false)
			assertProblem(t, err, "ACTIVATION_PENDING")
			_, err = c.WhoAmI(ctx, true)
			assertProblem(t, err, tc.want)
			kept, err := c.store.load(pending)
			if probes.Load() != 1 || err != nil || kept == nil || kept.Activation != login.Activation {
				t.Fatal("probe changed or retried the pending operation")
			}
		})
	}
}

func TestInterruptedReceiverAndCredentialRoutes(t *testing.T) {
	r := receiver{done: make(chan result, 1)}
	_, err := r.interrupt(stale)
	if !r.used || err != stale {
		t.Fatal("cancelled receiver not closed")
	}
	active := receiver{done: make(chan result, 1), used: true}
	active.done <- result{status: Status{Status: "verified"}}
	s, err := active.interrupt(stale)
	if s.Status != "verified" || err != nil {
		t.Fatal("abandoned accepted callback")
	}

	c := clientForTest(t, func(http.ResponseWriter, *http.Request) { t.Error("credential sent outside whitelist") })
	login := testLogin()
	for _, path := range []string{"/openapi/ai-share/release", "/openapi/ai-share/skill-bundle", "/openapi/workbuddy/read", "/openapi/ai-share/activate?token=ignored", "/openapi/ai-share/query/other", "//example.invalid", "/api/bi/cli/pair"} {
		assertProblem(t, c.server.send(context.Background(), &login, path, &struct{}{}), "INVALID_RESPONSE")
	}
	login.ExpiresAt = time.Now().Add(-time.Minute)
	login.Activation = ""
	if err := c.store.save(current, &login); err != nil {
		t.Fatal(err)
	}
	_, err = c.Schema(context.Background())
	assertProblem(t, err, "SHARE_EXPIRED")
	s, err = c.Status()
	if err != nil || s.Status != "expired" {
		t.Fatal("local expiry not reflected")
	}
}

func TestLogoutReportsWhetherRevocationWasConfirmed(t *testing.T) {
	var calls atomic.Int32
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/openapi/ai-share/revoke" {
			t.Error("unexpected logout request")
		}
		fmt.Fprint(w, `{"ok":true,"revoked":true}`)
	})
	for _, step := range []struct{ stored, local, confirmed bool }{
		{false, false, false}, {true, true, false}, {true, false, true}, {false, false, false},
	} {
		if step.stored {
			login := testLogin()
			login.Activation = ""
			if err := c.store.save(current, &login); err != nil {
				t.Fatal(err)
			}
		}
		status, err := c.Logout(t.Context(), step.local)
		if err != nil || status.RevocationConfirmed == nil || *status.RevocationConfirmed != step.confirmed ||
			strings.Contains(status.Notice, "未向服务端确认") == step.confirmed {
			t.Fatal("server confirmation misreported", err)
		}
	}
	if calls.Load() != 1 {
		t.Error("an empty or local-only logout made a remote request")
	}
}
