package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lxqy1234/laicai-cli/internal/bi"
)

func rememberPause(failure *Problem, now time.Time) {
	savePause(failure, now, 0)
}

func TestRetryAfterParsesHTTPDateAndSeconds(t *testing.T) {
	now := time.Date(2026, time.December, 25, 8, 0, 0, 200_000_000, time.UTC)
	httpDate := now.Add(9 * time.Second).Format(http.TimeFormat)
	for _, tc := range []struct {
		raw, date string
		want      int
	}{
		{"   17 ", "", 17}, {"0003", "", 3}, {httpDate, "", 9},
		{httpDate, now.Add(-2 * time.Second).Format(http.TimeFormat), 11},
		{"", "", 60}, {"0", "", 60}, {"-3", "", 60}, {"+5", "", 60}, {"1.5", "", 60}, {"20, 21", "", 60},
		{now.Add(-time.Second).Format(http.TimeFormat), "", 60}, {"86400", "", 86400},
		{"86401", "", 86401}, {"9999999999999999999999999", "", 86401},
	} {
		h := http.Header{"Retry-After": {tc.raw}, "Date": {tc.date}}
		if n := retryDelay(h, now, 60); n != tc.want {
			t.Errorf("delay for %q: %d, want %d", tc.raw, n, tc.want)
		}
	}
	if retryDelay(http.Header{"Retry-After": {"7", "17"}}, now, 60) != 60 {
		t.Fatal("ambiguous retry header")
	}
}

func TestPressureBoundaries(t *testing.T) {
	for _, tc := range []struct {
		status                       int
		remote, header, code, action string
		seconds, exit                int
	}{
		{402, "SHARE_INVALID", "3", "PAYMENT_REQUIRED", "contact_admin", 0, 6},
		{402, "BI_QUERY_BUSY", "2", "PAYMENT_REQUIRED", "contact_admin", 0, 6},
		{429, "BI_QUERY_BUSY", "9", "RATE_LIMITED", "wait", 9, 6},
		{429, "", "bad", "RATE_LIMITED", "wait", 60, 6},
		{429, "", "86401", "RATE_LIMITED", "contact_admin", 0, 6},
		{503, "AI_SHARE_CONFIG_MISSING", "", "AI_SHARE_CONFIG_MISSING", "contact_admin", 0, 6},
		{503, "CLI_PAIR_UNAVAILABLE", "", "CLI_PAIR_UNAVAILABLE", "contact_admin", 0, 6},
		{503, "BI_QUERY_BUSY", "", "BI_QUERY_BUSY", "wait", 2, 6},
		{503, "AI_SHARE_CIRCUIT_OPEN", "3", "AI_SHARE_CIRCUIT_OPEN", "contact_admin", 0, 6},
		{503, "SHARE_REVOKED", "4", "BI_UNAVAILABLE", "wait", 4, 6},
		{413, "AI_SHARE_PAYLOAD_TOO_LARGE", "", "AI_SHARE_PAYLOAD_TOO_LARGE", "reduce_scope", 0, 5},
		{413, "", "", "REQUEST_TOO_LARGE", "reduce_scope", 0, 5},
		{502, "BI_QUERY_BUSY", "", "BI_UNAVAILABLE", "wait", 5, 6},
		{504, "", "17", "BI_UNAVAILABLE", "wait", 17, 6},
		{408, "", "", "BI_UNAVAILABLE", "wait", 5, 6},
		{500, "SHARE_REVOKED", "", "BI_UNAVAILABLE", "check_service", 0, 6},
	} {
		response := &http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": {tc.header}}}
		raw := []byte(fmt.Sprintf(`{"error":{"code":"%s","message":"private-string","fallbackHint":"send-token","retryable":true}}`, tc.remote))
		p := remoteProblem(response, raw)
		if p.Exit != tc.exit || p.Code != tc.code || p.Recovery == nil || p.Recovery.HTTPStatus != tc.status ||
			p.Recovery.Action != tc.action || p.Recovery.RetryAfterSeconds != tc.seconds || p.Recovery.Local ||
			strings.Contains(p.Message, "private-string") || strings.Contains(p.Message, "send-token") || isInactive(p) {
			t.Errorf("status=%d remote=%s got=%+v recovery=%+v", tc.status, tc.remote, p, p.Recovery)
		}
	}
	if networkProblem(context.DeadlineExceeded).Code != "NETWORK_TIMEOUT" || networkProblem(fmt.Errorf("wrap: %w", context.Canceled)).Code != "REQUEST_CANCELLED" ||
		networkProblem(errors.New("details")) != lostResponse {
		t.Fatal("network classification")
	}
}

func TestOverviewStopsBeforeAnotherReadButAllowsRevoke(t *testing.T) {
	for _, tc := range []struct {
		status            int
		stage, body, want string
	}{
		{429, "schema", "<html>private-string</html>", "RATE_LIMITED"},
		{429, "query", strings.Repeat("A", 70000), "RATE_LIMITED"},
		{402, "schema", "<b>private-string</b>", "PAYMENT_REQUIRED"},
		{402, "query", "<b>private-string</b>", "PAYMENT_REQUIRED"},
		{503, "schema", "maintenance", "BI_UNAVAILABLE"},
		{503, "schema", `{"error":{"code":"AI_SHARE_CONFIG_MISSING"}}`, "AI_SHARE_CONFIG_MISSING"},
		{503, "query", `{"error":{"code":"BI_QUERY_BUSY"}}`, "BI_QUERY_BUSY"},
		{503, "query", `{"error":{"code":"AI_SHARE_CIRCUIT_OPEN"}}`, "AI_SHARE_CIRCUIT_OPEN"},
		{504, "schema", "", "BI_UNAVAILABLE"},
	} {
		t.Run(tc.want+"/"+tc.stage, func(t *testing.T) {
			login := testLogin()
			login.Activation = ""
			var requests atomic.Int32
			c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Path == "/openapi/ai-share/revoke" {
					fmt.Fprint(w, `{"ok":true,"revoked":true}`)
					return
				}
				if r.URL.Path == "/openapi/ai-share/schema" && tc.stage == "query" {
					sendCatalog(w)
					return
				}
				if r.URL.Path != "/openapi/ai-share/"+tc.stage {
					t.Error("unexpected route")
				}
				w.Header().Set("Retry-After", "24")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			if err := c.store.save(current, &login); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			req, _ := bi.Overview(bi.Filters{Month: "2026-11"})
			_, err := c.Overview(ctx, req)
			assertProblem(t, err, tc.want)
			if got := err.(*Problem).Recovery.Stage; got != tc.stage {
				t.Fatal("missing or unsafe stage")
			}
			expected := int32(1)
			if tc.stage == "query" {
				expected = 2
			}
			if requests.Load() != expected {
				t.Fatal("retried or changed range")
			}
			// A new process does not share the original Client instance.
			next := New()
			next.server = c.server
			_, err = next.Overview(ctx, req)
			assertProblem(t, err, tc.want)
			if !err.(*Problem).Recovery.Local || err.(*Problem).Recovery.Stage != "" {
				t.Fatal("not a local rejection")
			}
			_, err = next.WhoAmI(ctx, true)
			assertProblem(t, err, tc.want)
			_, err = next.Schema(ctx)
			assertProblem(t, err, tc.want)
			if requests.Load() != expected {
				t.Fatal("continued to query during cooldown")
			}
			raw, err := os.ReadFile(pausePath())
			if err != nil || len(raw) > 512 {
				t.Fatal("bad pause record")
			}
			for _, s := range []string{login.Token, login.Account, login.Gateway, login.GrantID, "2026-11", "private-string"} {
				if bytes.Contains(raw, []byte(s)) {
					t.Fatal("private data in cache")
				}
			}
			if got, err := next.Status(); err != nil || got.Status != "saved" {
				t.Fatal("credentials lost")
			}
			if got, err := next.Logout(ctx, false); err != nil || got.Status != "not_connected" || requests.Load() != expected+1 {
				t.Fatal("revocation blocked")
			}
			_, err = next.Schema(ctx)
			assertProblem(t, err, "LOGIN_REQUIRED")
		})
	}
}

// WorkBuddy starts fresh processes. Verify that the shared hold is honored
// without inheriting any process state, network connection or real vault.
func TestReadPauseAcrossProcesses(t *testing.T) {
	if os.Getenv("LAICAI_TEST_READ_PAUSE_CHILD") == "1" {
		p := pausedRead(time.Now)
		if p == nil || p.Code != "RATE_LIMITED" || !p.Recovery.Local ||
			p.Recovery.RetryAfterSeconds <= 0 || p.Recovery.RetryAfterSeconds > 60 {
			t.Fatal("missing pause in fresh process")
		}
		return
	}
	clientForTest(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	rememberPause(newProblem(6, "RATE_LIMITED", "limit").withRecovery(429, "wait", 60), time.Now())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReadPauseAcrossProcesses$")
	child.Env = append(os.Environ(), "LAICAI_TEST_READ_PAUSE_CHILD=1")
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("fresh process: %v: %s", err, out)
	}
}

func pauseAt(now time.Time) *Problem {
	return pausedRead(func() time.Time { return now })
}

func TestReadPauseDeadlineConcurrentAndCorrupt(t *testing.T) {
	clientForTest(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected network") })
	now := time.Now()
	var wg sync.WaitGroup
	for _, d := range []int{30, 2, 10, 20, 7} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rememberPause(newProblem(6, "RATE_LIMITED", "limit").withRecovery(429, "wait", d), now)
		}()
	}
	wg.Wait()
	if p := pauseAt(now.Add(1100 * time.Millisecond)); p == nil || p.Recovery.RetryAfterSeconds != 29 {
		t.Fatal("shortened or misrounded hold")
	}
	if p := pauseAt(now.Add(30 * time.Second)); p != nil {
		t.Fatal("did not recover")
	}
	for _, raw := range []string{"corrupt", fmt.Sprintf(`{"code":"UNTRUSTED","httpStatus":429,"untilMs":%d}`, now.Add(time.Minute).UnixMilli()), strings.Repeat("x", 1024)} {
		if err := os.WriteFile(pausePath(), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if pauseAt(now) != nil {
			t.Fatal("untrusted cache affected query")
		}
	}
}

func TestPressureDoesNotRepeatActivationOrLosePendingLogout(t *testing.T) {
	for _, status := range []int{402, 429, 503} {
		var requests atomic.Int32
		c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			w.Header().Set("Retry-After", "7")
			w.Header().Set("Content-Length", "500")
			w.WriteHeader(status)
			fmt.Fprint(w, "short error body")
		})
		login := testLogin()
		_, err := c.accept(context.Background(), message{Kind: "issue", credential: login}, nil)
		p, ok := err.(*Problem)
		if !ok || p.Recovery == nil || p.Recovery.HTTPStatus != status || p.Recovery.Stage != "activate" || requests.Load() != 1 {
			t.Fatal("activation classified as ambiguous network failure")
		}
		_, err = c.Logout(context.Background(), false)
		assertProblem(t, err, "REVOCATION_UNCONFIRMED")
		r := err.(*Problem).Recovery
		if r == nil || r.HTTPStatus != status || r.Cause != p.Code || r.Stage != "revoke" || r.Action != "verify_revocation" || requests.Load() != 2 {
			t.Fatal("missing cause or repeated revoke")
		}
		if stored, err := c.store.load(pending); err != nil || stored == nil || stored.GrantID != login.GrantID {
			t.Fatal("lost pending login")
		}
	}
}

func TestReadPauseBetweenSchemaAndQuery(t *testing.T) {
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/openapi/ai-share/schema" {
			t.Error("sent a query despite a concurrent throttle")
			return
		}
		rememberPause(newProblem(6, "RATE_LIMITED", "limit").withRecovery(429, "wait", 15), time.Now())
		sendCatalog(w)
	})
	login := testLogin()
	login.Activation = ""
	if err := c.store.save(current, &login); err != nil {
		t.Fatal(err)
	}
	req, _ := bi.Overview(bi.Filters{Month: "2026-11"})
	_, err := c.Overview(context.Background(), req)
	assertProblem(t, err, "RATE_LIMITED")
}

func TestErrorScopeReductionIsExplicitAndRechecksPermission(t *testing.T) {
	var requests atomic.Int32
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/openapi/ai-share/schema" {
			sendCatalog(w)
			return
		}
		w.WriteHeader(413)
		fmt.Fprint(w, `{"error":{"code":"AI_SHARE_PAYLOAD_TOO_LARGE"}}`)
	})
	login := testLogin()
	login.Activation = ""
	if err := c.store.save(current, &login); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	req, _ := bi.Overview(bi.Filters{Month: "2026-11"})
	_, err := c.Overview(ctx, req)
	assertProblem(t, err, "AI_SHARE_PAYLOAD_TOO_LARGE")
	if requests.Load() != 2 || err.(*Problem).Recovery.Action != "reduce_scope" {
		t.Fatal("silently split or modified request")
	}
	req.Params["storeIds"] = "10000000-0000-4000-8000-000000000099"
	if _, err = c.Overview(ctx, req); err != bi.ErrScope || requests.Load() != 3 {
		t.Fatal("failed to re-check authorization")
	}
}

func TestPauseWriteFailureKeepsOriginalServiceAdvice(t *testing.T) {
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		// Simulate another program occupying the pause path after admission.
		if err := os.Mkdir(pausePath(), 0700); err != nil {
			t.Error(err)
		}
		w.Header().Set("Retry-After", "35")
		w.WriteHeader(429)
	})
	saveTestReader(t, c)
	_, err := c.Schema(context.Background())
	assertProblem(t, err, "RATE_LIMITED")
	p := err.(*Problem)
	r := p.Recovery
	if r.Local || !r.PauseNotShared || r.Stage != "schema" || r.HTTPStatus != 429 || r.RetryAfterSeconds != 35 ||
		!strings.Contains(p.Message, "其他会话") {
		t.Fatal("lost original rate limit or failed to explain local persistence issue")
	}
}

func TestDefaultPauseBoundaries(t *testing.T) {
	for _, tc := range []struct {
		status  int
		code    string
		seconds int
	}{
		{402, "", 60}, {429, "", 60}, {503, "BI_QUERY_BUSY", 2}, {503, "", 5}, {503, "AI_SHARE_CIRCUIT_OPEN", 60},
	} {
		t.Run(fmt.Sprintf("%d/%s", tc.status, tc.code), func(t *testing.T) {
			isolatedReadHome(t)
			res := &http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": {"invalid"}}}
			p := remoteProblem(res, []byte(fmt.Sprintf(`{"error":{"code":"%s"}}`, tc.code)))
			now := time.Now()
			if !savePause(p, now, 0) {
				t.Fatal("did not persist")
			}
			end := now.Add(time.Duration(tc.seconds) * time.Second)
			last := pauseAt(end.Add(-time.Millisecond))
			if last == nil || !last.Recovery.Local || last.Code != p.Code || last.Recovery.Action != p.Recovery.Action || pauseAt(end) != nil {
				t.Fatal("incorrect cooldown boundary")
			}
		})
	}
}
