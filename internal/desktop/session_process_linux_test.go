package desktop

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

// Make the test executable handle the same inherited descriptor as main.
// No production storage or user environment is passed to the child.
func init() {
	if yes, code := SessionHelper(); yes {
		os.Exit(code)
	}
}

func testProcessVault(t *testing.T) (socketItems, systemVault, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), strings.Repeat("临时 目录 ", 16))
	if os.Mkdir(home, 0700) != nil {
		t.Fatal("cannot create isolated HOME")
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/tmp/lc-missing-"+rand.Text())
	name := "lc.test." + rand.Text()
	scope, err := kernelSession(name)
	if err != nil {
		t.Fatal(err)
	}
	s := processStore(scope)
	b, err := s.backend()
	if err != nil {
		if os.Getenv("LAICAI_NATIVE_PROCESS_TEST") == "1" {
			t.Fatal("required private Unix socket backend unavailable")
		}
		t.Skip("Unix socket environment unavailable; process path not accepted")
	}
	v := systemVault{choose: func() (vaultBackend, error) { return b, nil }}
	t.Cleanup(func() {
		for _, slot := range []string{pending, current} {
			if err := v.remove(slot); err != nil {
				t.Error("temporary session cleanup failed", err)
			}
		}
		if _, err := os.Lstat(s.path); !errors.Is(err, os.ErrNotExist) {
			t.Error("temporary socket retained")
		}
	})
	return s, v, name
}

func TestLinuxProcessPendingPromotionRefreshAndLogout(t *testing.T) {
	// Process A stages and exits. B recovers and refreshes. Only after B's
	// unconfirmed logout does process C revoke under the same isolated HOME.
	if name := os.Getenv("LAICAI_TEST_PROCESS_NAME"); name != "" {
		if !regexp.MustCompile(`^lc\.test\.[A-Z2-7]{26,64}$`).MatchString(name) {
			t.Fatal("invalid test service")
		}
		if os.Getenv("LAICAI_TEST_PROCESS_OPERATION") == "logout" {
			var revoked atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/openapi/ai-share/revoke" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("k", 64) ||
					r.Header.Get("X-BI-Share-Token") != testLogin().Token {
					t.Error("wrong grant after process handoff")
				}
				revoked.Add(1)
				w.WriteHeader(http.StatusUnauthorized)
				fmt.Fprint(w, `{"error":{"code":"SHARE_REVOKED"}}`)
			}))
			defer srv.Close()
			c := Client{store: scopedVault(name), server: fixedGateway(srv.URL)}
			c.server.http.Transport = srv.Client().Transport
			if _, err := c.Logout(context.Background(), false); err != nil || revoked.Load() != 1 {
				t.Fatal("fresh process did not confirm revocation")
			}
			return
		}
		scope, err := kernelSession(name)
		if err != nil {
			t.Fatal(err)
		}
		login := testLogin()
		login.ExpiresAt, err = time.Parse(time.RFC3339Nano, os.Getenv("LAICAI_TEST_PROCESS_EXPIRY"))
		if err != nil {
			t.Fatal("invalid synthetic expiry")
		}
		v := systemVault{choose: processStore(scope).backend}
		if err := v.save(pending, &login); err != nil {
			t.Fatal(err)
		}
		return
	}
	login := testLogin()
	login.ExpiresAt = time.Now().UTC().Add(3 * time.Minute)
	var activated atomic.Int32
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-BI-Share-Token") != login.Token {
			t.Error("wrong temporary identity")
		}
		switch r.URL.Path {
		case "/openapi/ai-share/activate":
			activated.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "grantId": login.GrantID, "expiresAt": login.ExpiresAt})
		case "/openapi/ai-share/schema":
			sendCatalog(w)
		case "/openapi/ai-share/revoke":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			t.Error("unexpected temporary-grant endpoint")
		}
	})
	s, v, name := testProcessVault(t)
	if err := prepareVault(v, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.inspect(); err != keyring.ErrNotFound {
		t.Fatal("preflight left a helper running")
	}
	runChild := func(op string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		child := exec.CommandContext(ctx, "/proc/self/exe", "-test.run=^"+t.Name()+"$")
		child.Env = append(os.Environ(), "LAICAI_TEST_PROCESS_NAME="+name, "LAICAI_TEST_PROCESS_OPERATION="+op,
			"LAICAI_TEST_PROCESS_EXPIRY="+login.ExpiresAt.Format(time.RFC3339Nano))
		if err := child.Run(); err != nil {
			t.Fatal(op, "invocation failed", err)
		}
	}
	runChild("stage")
	first, err := s.inspect()
	if err != nil {
		t.Fatal("missing private socket")
	}
	reopened := scopedVault(name)
	record, err := reopened.load(pending)
	if err != nil || record == nil || record.Token != login.Token || !record.ExpiresAt.Equal(login.ExpiresAt) {
		t.Fatal("subsequent command did not recover pending")
	}
	c.store = reopened
	if status, err := c.Login(context.Background(), false, io.Discard); err != nil || !status.Temporary || status.Status != "verified" {
		t.Fatal("pending activation did not recover", err)
	}
	record.Activation = ""
	if p, err := v.load(pending); err != nil || p != nil {
		t.Fatal("pending survived promotion")
	}
	if prepareVault(v, true) != sessionRestart || prepareVault(v, false) != nil {
		t.Fatal("incorrect active-session preflight")
	}
	renewed := *record
	renewed.Token = ""
	renewed.Gateway = strings.Repeat("k", 64)
	if _, err := c.accept(context.Background(), message{Kind: "refresh", credential: renewed}, record); err != nil {
		t.Fatal("refresh failed", err)
	}
	replacement := login
	replacement.GrantID = "10000000-0000-4000-8000-000000000002"
	replacement.ExpiresAt = login.ExpiresAt.Add(time.Minute)
	// A cancelled/revoked grant can cause BI to send a replacement even when
	// the user didn't request --replace. Never activate that later expiry.
	_, err = c.accept(context.Background(), message{Kind: "issue", SourceGrantID: record.GrantID, credential: replacement}, record)
	if err != sessionRestart || activated.Load() != 1 {
		t.Fatal("unexpected reissue reached activation")
	}
	got, err := reopened.load(current)
	if err != nil || got == nil || got.Gateway != renewed.Gateway || !got.ExpiresAt.Equal(login.ExpiresAt) {
		t.Fatal("current grant lost or extended")
	}
	last, err := s.inspect()
	if err != nil || !os.SameFile(first, last) {
		t.Fatal("promotion or refresh spawned a new helper")
	}
	_, err = c.Logout(context.Background(), false)
	assertProblem(t, err, "REVOCATION_UNCONFIRMED")
	if kept, err := v.load(current); err != nil || kept == nil {
		t.Fatal("unconfirmed revocation erased the session")
	}
	runChild("logout")
	if _, err := os.Lstat(filepath.Dir(s.path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("logout retained helper state")
	}
}

func TestLinuxProcessExpiryAndInterruptedStartup(t *testing.T) {
	s, v, _ := testProcessVault(t)
	unused, _, _ := testProcessVault(t)
	if err := unused.start(); err != nil {
		t.Fatal(err)
	}
	if _, err := unused.call(sessionRequest{Op: "status"}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	c := testLogin()
	c.ExpiresAt = time.Now().UTC().Add(2 * time.Second)
	if err := v.save(pending, &c); err != nil {
		t.Fatal(err)
	}
	// Stalling a connection must not keep the process alive.
	stalled, err := net.DialTimeout("unix", s.path, time.Second)
	if err != nil {
		t.Fatal("could not stall test connection")
	}
	defer stalled.Close()
	stalled.SetDeadline(start.Add(startupLimit))
	var b [1]byte
	if _, err := stalled.Read(b[:]); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("stalled caller outlived session")
	}
	<-time.After(time.Until(start.Add(startupLimit + time.Second)))
	for _, worker := range []socketItems{s, unused} {
		if _, err := os.Lstat(worker.path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("abandoned helper stayed alive")
		}
	}
}

func TestLinuxProcessRecoveryAndUnsafePaths(t *testing.T) {
	s, _, _ := testProcessVault(t)
	if err := s.privateDir(true); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: s.path, Net: "unix"})
	if err != nil {
		t.Fatal("could not prepare a stale socket")
	}
	listener.SetUnlinkOnClose(false)
	listener.Close()
	if os.Chmod(s.path, 0600) != nil {
		t.Fatal("test socket permissions")
	}
	if _, err := s.get(current); err != keyring.ErrNotFound {
		t.Fatal("stale socket not recovered")
	}
	if err := s.privateDir(true); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(filepath.Dir(s.path))
	if os.Chmod(filepath.Dir(s.path), 0755) != nil || s.preflight(false) != sessionUnavailable {
		t.Fatal("a non-private directory must not host credentials")
	}
	if os.Chmod(filepath.Dir(s.path), 0700) != nil {
		t.Fatal("restore test directory permissions")
	}
	path := filepath.Join(t.TempDir(), "unrelated")
	if os.WriteFile(path, []byte("preserve"), 0600) != nil || os.Symlink(path, s.path) != nil {
		t.Fatal("cannot create test symlink")
	}
	defer os.Remove(s.path)
	if err := s.preflight(false); err != sessionUnavailable {
		t.Fatal("followed a symlink instead of a private socket")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "preserve" {
		t.Fatal("changed user file")
	}
}

func TestLinuxProcessRejectsMissingDescriptor(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/proc/self/exe", sessionArg)
	cmd.Env = []string{"GOTRACEBACK=none"}
	out, err := cmd.CombinedOutput()
	if err == nil || ctx.Err() != nil || len(out) != 0 {
		t.Fatal("manually invoking helper must fail quietly")
	}
}
