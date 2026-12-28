package desktop

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lxqy1234/laicai-cli/internal/bi"
)

// The four final responses race in one Windows user profile. Only the two
// successful overview preflights may complete before all four slots are full.
func TestWindowsMixedReadProcesses(t *testing.T) {
	const longest = 120
	cases := map[string]struct {
		stage, code, action string
		status, seconds     int
	}{
		"200":   {"schema", "OK", "", 200, 0},
		"402":   {"schema", "PAYMENT_REQUIRED", "contact_admin", 402, 0},
		"429":   {"query", "RATE_LIMITED", "wait", 429, longest},
		"503":   {"query", "BI_QUERY_BUSY", "wait", 503, 30},
		"probe": {"", "PAYMENT_REQUIRED", "contact_admin", 402, 0},
	}
	if base := os.Getenv("LAICAI_TEST_MIXED_URL"); base != "" {
		role := os.Getenv("LAICAI_TEST_MIXED_CASE")
		want, ok := cases[role]
		if !ok || !regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+$`).MatchString(base) {
			t.Fatal("INVALID_FIXTURE")
		}
		c := New()
		c.server = fixedGateway(base + "/" + role)
		saveTestReader(t, c)
		var err error
		if want.stage == "query" {
			q, buildErr := bi.Overview(bi.Filters{Month: "2026-11"})
			if buildErr != nil {
				t.Fatal("INVALID_FIXTURE")
			}
			_, err = c.Overview(t.Context(), q)
		} else {
			var cat bi.Catalog
			cat, err = c.Schema(t.Context())
			if want.status == 200 && (err != nil || len(cat.Datasets) != 1 || cat.Datasets[0].Dataset != bi.Realtime) {
				t.Fatal("INVALID_CATALOG")
			}
		}
		if want.status != 200 {
			p, ok := err.(*Problem)
			if !ok || p.Exit != 6 || p.Code != want.code || p.Recovery == nil {
				t.Fatal("WRONG_PROBLEM")
			}
			r := p.Recovery
			if r.PauseNotShared {
				t.Fatal("PAUSE_NOT_SHARED")
			}
			if r.HTTPStatus != want.status || r.Stage != want.stage || r.Local != (role == "probe") ||
				r.Action != want.action || r.RetryAfterSeconds != want.seconds {
				t.Fatal("WRONG_RECOVERY")
			}
		}
		fmt.Println("MIXED_OK")
		return
	}

	isolatedReadHome(t)
	t.Setenv("USERPROFILE", os.Getenv("LOCALAPPDATA"))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	var requests atomic.Int32
	var seen sync.Map
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		role, stage, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/openapi/ai-share/")
		tc, ok := cases[role]
		_, duplicate := seen.LoadOrStore(r.URL.Path, true)
		if !ok || role == "probe" || duplicate || r.Method != http.MethodGet {
			t.Error("UNEXPECTED_HTTP")
			w.WriteHeader(400)
			return
		}
		preflight := r.Header.Get("X-BI-CLI-Preflight")
		if tc.stage == "query" && stage == "schema" && preflight == "realtime" && r.URL.RawQuery == "" {
			sendCatalog(w)
			return
		}
		if stage != tc.stage || preflight != "" || (stage == "schema") != (r.URL.RawQuery == "") {
			t.Error("WRONG_STAGE")
			w.WriteHeader(400)
			return
		}
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return
		}
		if tc.status == 200 {
			sendCatalog(w)
			return
		}
		if tc.seconds != 0 {
			w.Header().Set("Retry-After", strconv.Itoa(tc.seconds))
		}
		w.WriteHeader(tc.status)
		fmt.Fprintf(w, `{"error":{"code":"%s"}}`, tc.code)
	}))
	defer srv.Close()

	run := func(role string) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWindowsMixedReadProcesses$")
		cmd.Env = append(os.Environ(), "LAICAI_TEST_MIXED_URL="+srv.URL, "LAICAI_TEST_MIXED_CASE="+role)
		out, err := cmd.CombinedOutput()
		if err == nil && bytes.Contains(out, []byte("MIXED_OK")) {
			return
		}
		// Never print raw child output: the test runner may include paths.
		for _, code := range []string{"INVALID_FIXTURE", "INVALID_CATALOG", "WRONG_PROBLEM", "PAUSE_NOT_SHARED", "WRONG_RECOVERY"} {
			if bytes.Contains(out, []byte(code)) {
				t.Errorf("case=%s error=%s", role, code)
				return
			}
		}
		t.Errorf("case=%s error=CHILD_FAILED", role)
	}
	var group sync.WaitGroup
	for _, role := range []string{"200", "402", "429", "503"} {
		group.Go(func() { run(role) })
	}
	for i := 0; i < 4; i++ {
		select {
		case <-entered:
		case <-ctx.Done():
			group.Wait()
			t.Fatalf("BARRIER_TIMEOUT entered=%d", i)
		}
	}
	start := time.Now()
	close(release)
	group.Wait()
	if requests.Load() != 6 {
		t.Fatalf("WRONG_HTTP_COUNT requests=%d", requests.Load())
	}
	now := time.Now()
	p := loadPause(pausePath(), now)
	if !p.Manual || p.Code != "PAYMENT_REQUIRED" || p.Status != 402 ||
		p.Until < start.Add(longest*time.Second).UnixMilli() || p.Until > now.Add(longest*time.Second).UnixMilli() {
		t.Error("WRONG_MERGED_PAUSE")
	}
	run("probe")
	if requests.Load() != 6 {
		t.Fatalf("PROBE_SENT_HTTP requests=%d", requests.Load())
	}
	if !t.Failed() {
		t.Log("schema=4 query=2 local=1 unshared=0 retries=0")
	}
}

// Two successive invocations, each in its own process and without a
// concurrent writer. For a limiting reply the second must stay local.
func TestWindowsSerialReadProcesses(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{200, "OK"}, {402, "PAYMENT_REQUIRED"}, {429, "RATE_LIMITED"}, {503, "BI_QUERY_BUSY"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			isolatedReadHome(t)
			var schemas, queries atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/openapi/ai-share/schema":
					schemas.Add(1)
					sendCatalog(w)
				case "/openapi/ai-share/query":
					queries.Add(1)
					if tc.status == 200 {
						fmt.Fprint(w, `{"ok":true,"schemaVersion":"1.0","dataset":"realtime","filters":{"month":"2026-11","storeIds":["10000000-0000-4000-8000-000000000002"]},"rowCount":0,"rows":[],"summary":{}}`)
						return
					}
					w.Header().Set("Retry-After", "30")
					w.WriteHeader(tc.status)
					fmt.Fprintf(w, `{"error":{"code":"%s"}}`, tc.want)
				default:
					t.Error("UNEXPECTED_HTTP")
					w.WriteHeader(400)
				}
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			local := 0
			for i := 0; i < 2; i++ {
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConcurrentReadProcesses$")
				cmd.Env = append(os.Environ(), "LAICAI_TEST_GATE_URL="+srv.URL, "LAICAI_TEST_GATE_CODE="+tc.want)
				out, err := cmd.CombinedOutput()
				stopped := bytes.Contains(out, []byte("stopped locally"))
				if err != nil || stopped != (i == 1 && tc.status != 200) {
					t.Errorf("SERIAL_FAILED position=%d", i)
				}
				if stopped {
					local++
				}
			}
			want := int32(1)
			if tc.status == 200 {
				want = 2
			}
			t.Logf("offered=2 schema=%d query=%d peak=1 local=%d", schemas.Load(), queries.Load(), local)
			if schemas.Load() != want || queries.Load() != want || int32(local) != 2-want {
				t.Error("SERIAL_COUNTS")
			}
		})
	}
}
