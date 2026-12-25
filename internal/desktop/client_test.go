package desktop

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
	"github.com/lxqy1234/laicai-cli/internal/bi"
)

func TestMain(m *testing.M) {
	keyring.MockInit()
	os.Exit(m.Run())
}

func testLogin() credential {
	return credential{GrantID: "10000000-0000-4000-8000-000000000001", Account: "测试店长",
		ExpiresAt: time.Now().UTC().Truncate(time.Second).Add(time.Hour),
		Gateway:   strings.Repeat("g", 32), Token: strings.Repeat("a", 64), Activation: strings.Repeat("p", 43)}
}

type failingVault struct {
	systemVault
	failSlot string
}

func (f failingVault) save(slot string, v *credential) error {
	if slot == f.failSlot {
		return storageError
	}
	return f.systemVault.save(slot, v)
}

func clientForTest(t *testing.T, handle http.HandlerFunc) *Client {
	t.Helper()
	keyring.MockInit()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("XDG_CACHE_HOME", home)
	srv := httptest.NewTLSServer(handle)
	t.Cleanup(srv.Close)
	g := fixedGateway(srv.URL)
	g.http.Transport = srv.Client().Transport
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &Client{server: g, pin: public, store: systemVault{}, open: func(string) error { t.Error("unexpected login"); return errors.New("unexpected login") }}
}

func sendCatalog(w http.ResponseWriter) {
	fmt.Fprint(w, `{"ok":true,"schemaVersion":"1.0","roleName":"店长","datasets":[{"dataset":"realtime","title":"实时经营","allowedParams":["month","storeIds"]}],"scope":{"allowedStoreIds":["10000000-0000-4000-8000-000000000002"],"storeCount":1}}`)
}

func assertProblem(t *testing.T, err error, code string) {
	t.Helper()
	var problem *Problem
	if !errors.As(err, &problem) || problem.Code != code {
		t.Errorf("expected %s, got %v", code, err)
	}
}

func TestActivationAndCrashRecovery(t *testing.T) {
	ctx := context.Background()
	login := testLogin()
	var attempts atomic.Int32
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+login.Gateway || r.Header.Get("X-BI-Share-Token") != login.Token {
			t.Error("credentials not sent separately")
		}
		if r.URL.Path == "/openapi/ai-share/schema" {
			if r.Header.Get("X-BI-CLI-Proof") != "" {
				t.Error("proof leaked")
			}
			sendCatalog(w)
			return
		}
		if r.URL.Path != "/openapi/ai-share/activate" || r.Method != "POST" || r.URL.RawQuery != "" ||
			r.Header.Get("X-BI-CLI-Proof") != login.Activation {
			t.Error("wrong activation request")
		}
		stored, err := (systemVault{}).load(pending)
		if err != nil || stored == nil || stored.Token != login.Token {
			t.Error("activation before pending save")
		}
		switch attempts.Add(1) {
		case 1:
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		case 2:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "grantId": login.GrantID, "expiresAt": login.ExpiresAt})
		default:
			w.WriteHeader(410)
			fmt.Fprint(w, `{"error":{"code":"CLI_PAIR_EXPIRED"}}`)
		}
	})
	old := login
	old.Token = strings.Repeat("b", 64)
	old.Activation = ""
	if err := c.store.save(current, &old); err != nil {
		t.Fatal(err)
	}
	c.store = failingVault{failSlot: pending}
	msg := message{Kind: "issue", credential: login}
	_, err := c.accept(ctx, msg, nil)
	assertProblem(t, err, "KEYRING_UNAVAILABLE")
	if attempts.Load() != 0 {
		t.Fatal("failed staging must not contact BI")
	}
	c.store = failingVault{failSlot: current}
	_, err = c.accept(ctx, msg, nil)
	assertProblem(t, err, "KEYRING_UNAVAILABLE")
	keep, _ := c.store.load(current)
	if attempts.Load() != 2 || keep == nil || keep.Token != old.Token {
		t.Fatal("missing idempotent retry or prior local record")
	}
	s, err := c.Status()
	if err != nil || s.Status != "pending" {
		t.Fatal("did not record recovery state")
	}
	_, err = c.Schema(ctx)
	assertProblem(t, err, "ACTIVATION_PENDING")
	c.store = systemVault{}
	s, err = c.Login(ctx, false, &bytes.Buffer{})
	if err != nil || s.Status != "verified" || s.LastVerifiedAt == nil {
		t.Fatal("did not recover using the same credential", err)
	}
	active, _ := c.store.load(current)
	p, _ := c.store.load(pending)
	if p != nil || active == nil || active.Token != login.Token || active.Activation != "" {
		t.Fatal("incorrect keychain state after verification")
	}
	raw, _ := json.Marshal(s)
	for _, secret := range []string{login.Gateway, login.Token, login.Activation, login.GrantID} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Error("sensitive field in status")
		}
	}
}

func TestRefreshAndLogout(t *testing.T) {
	ctx := context.Background()
	existing := testLogin()
	existing.Activation = ""
	next := existing
	next.Gateway = strings.Repeat("n", 32)
	next.Token = ""
	var reject atomic.Bool
	reject.Store(true)
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+next.Gateway || r.Header.Get("X-BI-Share-Token") != existing.Token {
			t.Error("wrong credentials during key-only renewal")
		}
		if reject.Load() {
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/openapi/ai-share/schema":
			sendCatalog(w)
		case "/openapi/ai-share/revoke":
			if r.Method != "POST" || r.URL.RawQuery != "" {
				t.Error("logout should have no query or target account")
			}
			fmt.Fprint(w, `{"ok":true,"revoked":true}`)
		default:
			t.Error("refresh must never activate a new grant")
		}
	})
	if err := c.store.save(current, &existing); err != nil {
		t.Fatal(err)
	}
	msg := message{Kind: "refresh", credential: next}
	wrong := msg
	wrong.GrantID = "10000000-0000-4000-8000-000000000009"
	_, err := c.accept(ctx, wrong, &existing)
	assertProblem(t, err, "PAIR_INVALID")
	_, err = c.accept(ctx, msg, &existing)
	assertProblem(t, err, "ACCESS_UNCONFIRMED")
	stored, _ := c.store.load(current)
	if stored.Gateway != existing.Gateway {
		t.Fatal("unverified key replaced active key")
	}
	reject.Store(false)
	if _, err := c.accept(ctx, msg, &existing); err != nil {
		t.Fatal(err)
	}
	stored, _ = c.store.load(current)
	if stored.Gateway != next.Gateway || stored.Token != existing.Token || !stored.ExpiresAt.Equal(existing.ExpiresAt) {
		t.Fatal("changed grant on refresh")
	}
	reject.Store(true)
	_, err = c.Logout(ctx, false)
	assertProblem(t, err, "REVOCATION_UNCONFIRMED")
	if a, _ := c.store.load(current); a == nil {
		t.Fatal("removed credential without confirming revocation")
	}
	reject.Store(false)
	if _, err := c.Logout(ctx, false); err != nil {
		t.Fatal(err)
	}
	if a, _ := c.store.load(current); a != nil {
		t.Fatal("retained credential after logout")
	}
}

func TestRealQueryContractAndScope(t *testing.T) {
	ctx := context.Background()
	login := testLogin()
	login.Activation = ""
	var calls atomic.Int32
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("X-BI-CLI-Version") != "1.4.0" || r.Header.Get("X-BI-CLI-Client") != "laicai-cli" ||
			r.Header.Get("Authorization") != "Bearer "+login.Gateway || r.Header.Get("X-BI-Share-Token") != login.Token {
			t.Error("live headers changed")
		}
		if r.URL.Path == "/openapi/ai-share/schema" {
			sendCatalog(w)
			return
		}
		calls.Add(1)
		if r.URL.RequestURI() != "/openapi/ai-share/query?dataset=realtime&month=2026-11" {
			t.Error("unexpected request")
		}
		fmt.Fprint(w, `{"ok":true,"schemaVersion":"1.0","dataset":"realtime","filters":{"month":"2026-11","storeIds":["10000000-0000-4000-8000-000000000002"]},"rowCount":1,"rows":[{"dr":1.23}],"summary":{"dr":1.23,"attain":null}}`)
	})
	if err := c.store.save(current, &login); err != nil {
		t.Fatal(err)
	}
	r, _ := bi.Overview(bi.Filters{Month: "2026-11"})
	out, err := c.Overview(ctx, r)
	if err != nil || string(out.Summary) != `{"dr":1.23,"attain":null}` {
		t.Error("server summary changed", err)
	}
	r.Params["storeIds"] = "10000000-0000-4000-8000-000000000002,10000000-0000-4000-8000-000000000003"
	if _, err := c.Overview(ctx, r); err != bi.ErrScope || calls.Load() != 1 {
		t.Fatal("should reject the whole request")
	}
}

func TestNetworkAndErrorBoundaries(t *testing.T) {
	var redirected atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { redirected.Store(true) }))
	defer target.Close()
	for _, test := range []struct {
		status       int
		code, expect string
	}{
		{302, "", "REDIRECT_BLOCKED"}, {401, "SHARE_EXPIRED", "SHARE_EXPIRED"}, {403, "DATASET_FORBIDDEN", "DATASET_FORBIDDEN"},
		{403, "CLI_VERSION_UNSUPPORTED", "CLI_VERSION_UNSUPPORTED"}, {403, "", "ACCESS_UNCONFIRMED"},
		{429, "RATE_LIMITED", "RATE_LIMITED"}, {502, "", "BI_UNAVAILABLE"}, {200, "", "INVALID_RESPONSE"},
		{403, "FORBIDDEN", "ACCESS_UNCONFIRMED"}, {502, "SHARE_INVALID", "BI_UNAVAILABLE"},
		{503, "CLI_PAIR_CONFLICT", "BI_UNAVAILABLE"}, {403, "SHARE_REVOKED", "ACCESS_UNCONFIRMED"},
	} {
		t.Run(test.expect, func(t *testing.T) {
			login := testLogin()
			c := clientForTest(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", target.URL)
				w.Header().Set("Retry-After", "27")
				w.WriteHeader(test.status)
				fmt.Fprintf(w, `{"error":{"code":"%s","message":"%s"}}`, test.code, login.Token)
			})
			_, err := c.server.catalog(context.Background(), &login)
			assertProblem(t, err, test.expect)
			if strings.Contains(err.Error(), login.Token) {
				t.Fatal("echoed response")
			}
			if test.status == 429 && !strings.Contains(err.Error(), "27") {
				t.Fatal("ignored Retry-After")
			}
			if test.status == 403 && test.code == "CLI_VERSION_UNSUPPORTED" && err.(*Problem).Exit != 42 {
				t.Fatal("version gate exit code")
			}
		})
	}
	if redirected.Load() {
		t.Fatal("redirect followed")
	}
}

func TestAuthLock(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("XDG_CACHE_HOME", home)
	release, err := lockSession()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	_, err = lockSession()
	assertProblem(t, err, "AUTH_BUSY")
}
