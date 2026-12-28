package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofrs/flock"
	"github.com/lxqy1234/laicai-cli/internal/bi"
)

const (
	accessA = "v1.abcdefghijklmnopqrstuv"
	accessB = "v1.0123456789abcdefghijkl"
	storeA  = "10000000-0000-4000-8000-000000000002"
	storeB  = "10000000-0000-4000-8000-000000000003"
)

// A BI fixture, not a local permission source. Change it between CLI calls
// to exercise both sides of the handshake and count every network attempt.
type policyFixture struct {
	sync.Mutex
	version      string
	stores       []string
	trace        []string
	queryVersion string
	queryStatus  int
	noOverview   bool
}

func (p *policyFixture) serve(w http.ResponseWriter, r *http.Request) {
	p.Lock()
	defer p.Unlock()
	action := strings.TrimPrefix(r.URL.Path, "/openapi/ai-share/")
	p.trace = append(p.trace, action)
	version := p.version
	if r.Header.Get("X-BI-CLI-Policy") != "v1" || strings.Contains(r.URL.String(), "v1.") {
		http.Error(w, "invalid negotiation", 400)
		return
	}
	out := map[string]any{"ok": true, "schemaVersion": "1.0"}
	switch action {
	case "schema":
		datasets := []bi.Dataset{{Dataset: "efficiency"}}
		if !p.noOverview {
			datasets = append(datasets, bi.Dataset{Dataset: "realtime", AllowedParams: []string{"month", "storeIds"}})
		} else {
			version = ""
		}
		out["roleName"] = "测试职务"
		out["datasets"] = datasets
		out["scope"] = bi.Scope{AllowedStoreIDs: p.stores, StoreCount: len(p.stores)}
	case "query":
		if p.queryStatus != 0 {
			w.WriteHeader(p.queryStatus)
			code := map[int]string{401: "SHARE_REVOKED", 403: "DATASET_FORBIDDEN", 429: "RATE_LIMITED"}[p.queryStatus]
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code}})
			return
		}
		ids := p.stores
		if value := r.URL.Query().Get("storeIds"); value != "" {
			ids = strings.Split(value, ",")
		}
		if p.queryVersion != "" {
			version = p.queryVersion
		}
		out["dataset"] = "realtime"
		out["filters"] = bi.AppliedFilters{Month: "2026-11", StoreIDs: ids}
		out["summary"] = map[string]any{"fact": "business-result-only"}
		out["rows"] = []any{}
	default:
		http.Error(w, "route", 404)
		return
	}
	if version != "" {
		out["accessVersion"] = version
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (p *policyFixture) expect(t *testing.T, want string) {
	t.Helper()
	p.Lock()
	defer p.Unlock()
	if got := strings.Join(p.trace, ","); got != want {
		t.Fatalf("requests = %q, want %q", got, want)
	}
	p.trace = nil
}

func (p *policyFixture) update(change func()) {
	p.Lock()
	defer p.Unlock()
	change()
}

func overviewRequest(t *testing.T, ids string) bi.Request {
	t.Helper()
	r, err := bi.Overview(bi.Filters{Month: "2026-11", StoreIDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAccessHandshakeFollowsLiveBI(t *testing.T) {
	p := &policyFixture{version: accessA, stores: []string{storeA}}
	c := clientForTest(t, p.serve)
	saveTestReader(t, c)
	ctx := context.Background()
	query := func(ids string, want string) {
		t.Helper()
		v, err := c.Overview(ctx, overviewRequest(t, ids))
		if err != nil || !bytes.Contains(v.Summary, []byte("business-result-only")) {
			t.Fatal("no result", err)
		}
		raw, _ := json.Marshal(v)
		if bytes.Contains(raw, []byte("accessVersion")) {
			t.Fatal("internal handshake escaped to stdout")
		}
		p.expect(t, want)
	}
	query("", "schema,query")
	query(storeA, "query")
	p.update(func() { p.version = accessB; p.stores = []string{storeA, storeB} })
	query(storeB, "schema,query") // a local miss must not hide a fresh grant
	query("", "query")
	p.update(func() { p.version = accessA; p.stores = []string{storeB} })
	query("", "query,schema") // never replay a successful result
	query("", "query")
	if _, err := c.Overview(ctx, overviewRequest(t, storeA+","+storeB)); err != bi.ErrScope {
		t.Fatal("partial scope", err)
	}
	p.expect(t, "schema")
	p.update(func() { p.queryStatus = 403; p.noOverview = true })
	_, err := c.Overview(ctx, overviewRequest(t, ""))
	assertProblem(t, err, "DATASET_FORBIDDEN")
	p.expect(t, "query")
	if _, err = c.Overview(ctx, overviewRequest(t, "")); err != bi.ErrDataset {
		t.Fatal("removed dataset", err)
	}
	p.expect(t, "schema")
	p.update(func() { p.queryStatus = 0; p.noOverview = false })
	query("", "schema,query")
	// A live directory command never returns only the cached projection.
	catalog, err := c.Schema(ctx)
	if err != nil || len(catalog.Datasets) != 2 {
		t.Fatalf("missing live catalog: %v", err)
	}
	who, err := c.WhoAmI(ctx, false)
	if err != nil || who.DatasetCount != 2 {
		t.Fatalf("missing live identity: %v", err)
	}
	p.expect(t, "schema,schema")
	query("", "query")
	p.update(func() { p.queryStatus = 401 })
	_, err = c.Overview(ctx, overviewRequest(t, ""))
	assertProblem(t, err, "SHARE_REVOKED")
	p.expect(t, "query")
}

func TestAccessHandshakeDowngradeAndUnstablePolicy(t *testing.T) {
	p := &policyFixture{version: accessA, stores: []string{storeA}}
	c := clientForTest(t, p.serve)
	login := testLogin()
	login.Activation = ""
	ctx := context.Background()
	if _, err := c.verifyAndSave(ctx, &login, false); err != nil {
		t.Fatal(err)
	}
	r := overviewRequest(t, "")
	if _, err := c.Overview(ctx, r); err != nil {
		t.Fatal(err)
	}
	p.expect(t, "schema,query")
	p.update(func() { p.version = "" })
	for _, want := range []string{"query,schema", "schema,query", "schema,query"} {
		if _, err := c.Overview(ctx, r); err != nil {
			t.Fatal(err)
		}
		p.expect(t, want)
	}
	p.update(func() { p.version = accessA; p.queryVersion = accessB })
	out, err := c.Overview(ctx, r)
	assertProblem(t, err, "CLI_POLICY_CHANGED")
	if out.Summary != nil {
		t.Fatal("unstable version exposed rows")
	}
	p.expect(t, "schema,query,schema")
	p.update(func() { p.queryVersion = ""; p.version = "v1.not-a-valid-version" })
	_, err = c.Schema(ctx)
	assertProblem(t, err, "INVALID_RESPONSE")
	p.expect(t, "schema")
}

func TestAccessHandshakeNoRetriesDuringCooldown(t *testing.T) {
	for _, status := range []int{402, 429, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			p := &policyFixture{version: accessA, stores: []string{storeA}, queryStatus: status}
			c := clientForTest(t, p.serve)
			saveTestReader(t, c)
			ctx := context.Background()
			if _, err := c.Schema(ctx); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				v, err := c.Overview(ctx, overviewRequest(t, ""))
				if err == nil || v.Summary != nil {
					t.Fatal("missing pause")
				}
			}
			p.expect(t, "schema,query")
		})
	}
}

func TestAccessRefreshFailureWithholdsResult(t *testing.T) {
	p := &policyFixture{version: accessA, stores: []string{storeA}}
	reconciling := atomic.Bool{}
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/openapi/ai-share/schema" && reconciling.Load() {
			p.update(func() { p.trace = append(p.trace, "limited-schema") })
			w.Header().Set("Retry-After", "10")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		p.serve(w, r)
	})
	saveTestReader(t, c)
	ctx := context.Background()
	if _, err := c.Schema(ctx); err != nil {
		t.Fatal(err)
	}
	p.update(func() { p.version = accessB; p.stores = []string{storeA, storeB} })
	reconciling.Store(true)
	for i := range 2 {
		v, err := c.Overview(ctx, overviewRequest(t, ""))
		assertProblem(t, err, "RATE_LIMITED")
		recovery := err.(*Problem).Recovery
		if v.Summary != nil || recovery == nil || (i == 0 && recovery.Stage != "schema") || recovery.Local != (i == 1) {
			t.Fatal("expected a withheld result and then a local pause")
		}
	}
	p.expect(t, "schema,query,limited-schema")
}

func TestAccessCacheLifetimeIsolationAndRecovery(t *testing.T) {
	p := &policyFixture{version: accessA, stores: []string{storeA}}
	c := clientForTest(t, p.serve)
	saveTestReader(t, c)
	ctx := context.Background()
	r := overviewRequest(t, "")
	now := time.Now()
	currentLogin, err := c.store.load(current)
	if err != nil || currentLogin == nil {
		t.Fatal(err)
	}
	catalog, err := c.server.readCatalog(ctx, currentLogin, false)
	if err != nil {
		t.Fatal(err)
	}
	p.expect(t, "schema")
	path := c.server.overviewFile
	info, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("private scope file", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{currentLogin.Token, currentLogin.Gateway, currentLogin.GrantID, storeA, accessA,
		"efficiency", "测试职务", "month", "business-result-only"} {
		if bytes.Contains(raw, []byte(v)) {
			t.Fatal("sensitive value on disk")
		}
	}
	checked := func(server gateway, login credential, at time.Time, want bool) {
		t.Helper()
		value, found := server.loadOverview(&login, at)
		if found != want {
			t.Fatalf("cache hit=%v want %v", found, want)
		}
		if found && (len(value.Datasets) != 1 || value.Datasets[0].Dataset != bi.Realtime || value.RoleName != "") {
			t.Fatal("cached more than the preflight")
		}
	}
	checked(c.server, *currentLogin, now.Add(time.Minute), true)
	checked(c.server, *currentLogin, now.Add(overviewTTL+time.Second), false)
	checked(c.server, *currentLogin, now.Add(-time.Hour), false)
	other := *currentLogin
	other.Token = strings.Repeat("b", 64)
	checked(c.server, other, now.Add(time.Minute), false)
	other = *currentLogin
	other.GrantID = storeB
	checked(c.server, other, now.Add(time.Minute), false)
	checked(fixedGateway("https://other.invalid"), *currentLogin, now.Add(time.Minute), false)
	other = *currentLogin
	other.ExpiresAt = now.Add(2 * time.Minute)
	c.server.saveOverview(&other, catalog, now)
	checked(c.server, other, other.ExpiresAt.Add(-time.Second), true)
	checked(c.server, other, other.ExpiresAt, false)
	// Tampering, truncation and resource limits must fall back to a real
	// preflight and can never produce an offline answer.
	raw[len(raw)-1] ^= 1
	for _, invalid := range [][]byte{raw, raw[:4], make([]byte, maxOverviewBytes+1)} {
		if err = os.WriteFile(path, invalid, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = c.Overview(ctx, r); err != nil {
			t.Fatal(err)
		}
		p.expect(t, "schema,query")
	}
	if _, err = c.Logout(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("logout retained preflight metadata")
	}
	// A cache path owned by something else must neither be followed nor replaced.
	saveTestReader(t, c)
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err = c.Overview(ctx, r); err != nil {
			t.Fatal(err)
		}
		p.expect(t, "schema,query")
	}
	if info, err = os.Stat(path); err != nil || !info.IsDir() {
		t.Fatal("cache replaced a foreign directory")
	}
	if runtime.GOOS == "windows" {
		return
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// A dangling lock link must not lead the optional lock to create its target.
	lockPath := path + ".lock"
	if err = os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "foreign-lock")
	if err = os.Symlink(target, lockPath); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(t.TempDir(), "other")
	if err = os.WriteFile(victim, []byte("do-not-overwrite"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(victim, path); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Overview(ctx, r); err != nil {
		t.Fatal(err)
	}
	p.expect(t, "schema,query")
	if _, err = c.Logout(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("cache followed a foreign lock")
	}
	if link, err := os.Readlink(path); err != nil || link != victim {
		t.Fatal("cache replaced a link")
	}
	if content, err := os.ReadFile(victim); err != nil || string(content) != "do-not-overwrite" {
		t.Fatal("foreign target changed")
	}
}

func TestAccessHandshakeAcrossProcesses(t *testing.T) {
	isolatedReadHome(t)
	p := &policyFixture{version: accessA, stores: []string{storeA}}
	server := httptest.NewServer(http.HandlerFunc(p.serve))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, want := range []string{"schema,query", "query"} {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConcurrentReadProcesses$")
		cmd.Env = append(os.Environ(), "LAICAI_TEST_GATE_URL="+server.URL, "LAICAI_TEST_GATE_CODE=OK")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child: %v %s", err, out)
		}
		p.expect(t, want)
	}
}

func TestAccessColdStartCoalescesDirectoryOnly(t *testing.T) {
	checkColdStart(t, 120*time.Millisecond)
}

func TestAccessSlowColdStartCoalescesDirectoryOnly(t *testing.T) {
	// The first successful handshake can outlast the old one-second lock
	// timeout. Other readers must not start their own schema requests.
	checkColdStart(t, 1250*time.Millisecond)
}

func TestAccessBusyCatalogStopsLocally(t *testing.T) {
	c := clientForTest(t, func(http.ResponseWriter, *http.Request) {
		t.Error("a blocked or expired reader sent a request")
	})
	c.server.overviewFile = filepath.Join(t.TempDir(), "overview")
	writer := flock.New(c.server.overviewFile + ".lock")
	if locked, err := writer.TryLock(); err != nil || !locked {
		t.Fatal("failed to hold catalog lock", err)
	}
	defer writer.Unlock()
	r := overviewRequest(t, "")
	synctest.Test(t, func(t *testing.T) {
		login := testLogin()
		check := func(ctx context.Context, code string) {
			t.Helper()
			_, err := c.server.overviewCatalog(ctx, &login, r, nil)
			assertProblem(t, err, code)
			if code != "SHARE_EXPIRED" {
				p, ok := err.(*Problem)
				if !ok || p.Recovery == nil || !p.Recovery.Local || p.Recovery.Stage != "schema" {
					t.Fatal("missing local directory wait attribution")
				}
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		check(ctx, "READ_TIMEOUT")
		// A post-query permission check must not claim nothing was sent.
		required := accessA
		_, err := c.server.overviewCatalog(ctx, &login, r, &required)
		assertProblem(t, err, "READ_TIMEOUT")
		if !strings.Contains(err.Error(), "原查询已发送") || !strings.Contains(err.Error(), "未使用本次结果") {
			t.Fatal("post-query timeout lost the original request state")
		}
		start := time.Now()
		check(t.Context(), "READ_QUEUE_FULL")
		if time.Since(start) != maxReadWait {
			t.Fatal("directory wait exceeded or ignored the local queue budget")
		}
		// The writer leaves no cache. An expired waiter cannot fetch a new one.
		login.ExpiresAt = time.Now().Add(50 * time.Millisecond)
		time.AfterFunc(100*time.Millisecond, func() { _ = writer.Unlock() })
		check(t.Context(), "SHARE_EXPIRED")
	})
}

func checkColdStart(t *testing.T, firstDelay time.Duration) {
	t.Helper()
	isolatedReadHome(t)
	p := &policyFixture{version: accessA, stores: []string{storeA}}
	var schemas, queries atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/openapi/ai-share/schema" {
			if schemas.Add(1) == 1 {
				// Keep the catalog in flight as the other three processes arrive.
				<-time.After(firstDelay)
			}
		} else {
			queries.Add(1)
		}
		p.serve(w, r)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var jobs []*exec.Cmd
	for range maxReads {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConcurrentReadProcesses$")
		cmd.Env = append(os.Environ(), "LAICAI_TEST_GATE_URL="+server.URL, "LAICAI_TEST_GATE_CODE=OK")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, cmd)
	}
	for _, cmd := range jobs {
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}
	t.Logf("processes=%d schema=%d query=%d", len(jobs), schemas.Load(), queries.Load())
	if schemas.Load() != 1 || queries.Load() != maxReads {
		t.Fatal("concurrent readers must share the catalog, never the results")
	}
}
