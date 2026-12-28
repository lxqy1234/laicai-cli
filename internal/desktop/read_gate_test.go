package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/lxqy1234/laicai-cli/internal/bi"
)

func saveTestReader(t *testing.T, c *Client) {
	t.Helper()
	login := testLogin()
	login.Activation = ""
	if err := c.store.save(current, &login); err != nil {
		t.Fatal(err)
	}
}

func isolatedReadHome(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"HOME", "LOCALAPPDATA", "XDG_CACHE_HOME"} {
		t.Setenv(k, dir)
	}
}

// Ten fresh OS processes sharing just one synthetic user's cache, not a
// shared Go semaphore. Hold the first four at query after all four catalogs.
func TestConcurrentReadProcesses(t *testing.T) {
	runReadProcesses(t, false)
}

// Force successive, longer Retry-After values to test actual replacements,
// not just the much more frequent reuse of the first published record.
func TestStaggeredPauseRecords(t *testing.T) {
	runReadProcesses(t, true)
}

// Deliberately hold the existing record open, then hold a shared lock.
// Record these controls separately from normal multiprocess observations.
func TestPauseWriterControls(t *testing.T) {
	isolatedReadHome(t)
	p := newProblem(6, "RATE_LIMITED", "test").withRecovery(429, "wait", 30)
	now := time.Now()
	if !savePause(p, now, 0) {
		t.Fatal("seed")
	}
	oldTrace := pauseTrace
	defer func() { pauseTrace = oldTrace }()
	var stage, code string
	pauseTrace = func(s string, e error) {
		stage, code = s, diagnosticCode(e)
	}
	handle, err := os.Open(pausePath())
	if err != nil {
		t.Fatal("open control")
	}
	later := now.Add(time.Second)
	ok := savePause(p, later, 0)
	t.Logf("CONTROL FILE %s %s", stage, code)
	if handle.Close() != nil {
		t.Fatal("close control")
	}
	// On Unix a held reader does not prevent replacing its path. A native
	// Windows open handle without delete sharing must block the replacement.
	if runtime.GOOS == "windows" {
		if ok || stage != "replace" || code == "OK" {
			t.Fatal("unexpected file control")
		}
		if v := loadPause(pausePath(), time.Now()); v.Until != now.Add(30*time.Second).UnixMilli() {
			t.Fatal("previous record damaged")
		}
	}
	if !savePause(p, later, 0) {
		t.Fatal("no file recovery")
	}
	lock := flock.New(pausePath() + ".lock")
	if ok, err := lock.TryRLock(); err != nil || !ok {
		t.Fatal("lock control")
	}
	defer lock.Unlock()
	last := later.Add(time.Second)
	ok = savePause(p, last, 0)
	t.Logf("CONTROL LOCK %s %s", stage, code)
	if ok || stage != "writer_lock" || code != "TIMEOUT" {
		t.Fatal("unexpected lock control")
	}
	if lock.Unlock() != nil || !savePause(p, last, 0) {
		t.Fatal("no lock recovery")
	}
	if v := loadPause(pausePath(), time.Now()); v.Until != last.Add(30*time.Second).UnixMilli() {
		t.Fatal("recovery lost deadline")
	}
	if files, err := filepath.Glob(filepath.Join(filepath.Dir(pausePath()), ".read-pause-*")); err != nil || len(files) != 0 {
		t.Fatal("temporary file leak")
	}
}

// Hold a real, expired pause file across a real response. Release it only
// after the first access-denied result, not on an assumed timer.
func TestTemporaryPauseFileInUse(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
	}{{429, "RATE_LIMITED"}, {503, "BI_QUERY_BUSY"}} {
		t.Run(tc.code, func(t *testing.T) {
			var requests atomic.Int32
			c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Retry-After", "30")
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, `{"error":{"code":"%s"}}`, tc.code)
			})
			saveTestReader(t, c)
			old := newProblem(6, tc.code, "test").withRecovery(tc.status, "wait", 30)
			if !savePause(old, time.Now().Add(-time.Minute), 0) {
				t.Fatal("seed")
			}
			f, err := os.Open(pausePath())
			if err != nil {
				t.Fatal("open control")
			}
			defer func() {
				if f != nil {
					_ = f.Close()
				}
			}()
			oldTrace := pauseTrace
			defer func() { pauseTrace = oldTrace }()
			retries := 0
			pauseTrace = func(stage string, err error) {
				if stage != "replace_retry" {
					return
				}
				retries++
				t.Logf("CONTROL TRANSIENT %s %s", stage, diagnosticCode(err))
				if retries != 1 || diagnosticCode(err) != "5" || f.Close() != nil {
					t.Fatal("unexpected retry")
				}
				f = nil
			}
			_, err = c.Schema(t.Context())
			assertProblem(t, err, tc.code)
			p, ok := err.(*Problem)
			if !ok || p.Recovery == nil || p.Recovery.PauseNotShared || p.Recovery.Local || p.Recovery.RetryAfterSeconds != 30 {
				t.Fatal("lost original advice or failed to share")
			}
			if runtime.GOOS == "windows" && retries != 1 {
				t.Fatal("file conflict did not exercise recovery")
			}
			_, err = c.Schema(t.Context())
			assertProblem(t, err, tc.code)
			p, ok = err.(*Problem)
			if !ok || p.Recovery == nil || !p.Recovery.Local || requests.Load() != 1 {
				t.Fatal("retried the network instead of the local file")
			}
		})
	}
}

func TestFullDayPauseUsesLockedClock(t *testing.T) {
	isolatedReadHome(t)
	issued := time.Now()
	p := newProblem(6, "RATE_LIMITED", "test").withRecovery(429, "wait", maxPauseSeconds)
	if !savePause(p, issued, 0) {
		t.Fatal("seed")
	}
	// A timestamp sampled before acquiring this shared lock can make a
	// newly published full-day hold look longer than the permitted maximum.
	got := pausedRead(func() time.Time {
		other := flock.New(pausePath() + ".lock")
		if ok, err := other.TryLock(); ok || err != nil {
			_ = other.Unlock()
			t.Fatal("clock sampled outside protected read")
		}
		return issued
	})
	if got == nil || got.Code != p.Code || got.Recovery.RetryAfterSeconds != maxPauseSeconds {
		t.Fatal("full-day hold lost")
	}
	if pauseAt(issued.Add(maxPauseSeconds*time.Second)) != nil {
		t.Fatal("did not resume at deadline")
	}
}

func pauseAt(now time.Time) *Problem {
	return pausedRead(func() time.Time { return now })
}

func diagnosticCode(err error) string {
	var num syscall.Errno
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "TIMEOUT"
	case errors.As(err, &num):
		return strconv.Itoa(int(num))
	case err != nil:
		return "OTHER"
	}
	return "OK"
}

func runReadProcesses(t *testing.T, stagger bool) {
	if url := os.Getenv("LAICAI_TEST_GATE_URL"); url != "" {
		if !regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+$`).MatchString(url) {
			t.Fatal("loopback fixture required")
		}
		c := New()
		c.server = fixedGateway(url)
		saveTestReader(t, c)
		var trace []string
		pauseTrace = func(stage string, err error) {
			trace = append(trace, "PAUSE "+stage+" "+diagnosticCode(err))
		}
		q, _ := bi.Overview(bi.Filters{Month: "2026-11"})
		_, err := c.Overview(context.Background(), q)
		for _, line := range trace {
			fmt.Println(line)
		}
		want := os.Getenv("LAICAI_TEST_GATE_CODE")
		if want == "OK" {
			if err != nil {
				t.Fatal(err)
			}
			return
		}
		assertProblem(t, err, want)
		if p, ok := err.(*Problem); ok && p.Recovery != nil {
			if p.Recovery.PauseNotShared {
				t.Fatalf("failed to share %s at %s", p.Code, p.Recovery.Stage)
			}
			if p.Recovery.Local {
				fmt.Println("stopped locally")
			}
		}
		return
	}
	for _, tc := range []struct {
		status int
		want   string
	}{
		{200, "OK"}, {402, "PAYMENT_REQUIRED"}, {429, "RATE_LIMITED"}, {503, "BI_QUERY_BUSY"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			isolatedReadHome(t)
			const total = 10
			var schemas, queries, active, peak atomic.Int32
			entered := make(chan struct{}, total)
			barrier := make(chan struct{})
			resume := sync.OnceFunc(func() { close(barrier) })
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/openapi/ai-share/schema" {
					if r.Header.Get("X-BI-CLI-Preflight") != "realtime" || r.URL.RawQuery != "" {
						t.Error("wrong projection")
					}
					schemas.Add(1)
					n := active.Add(1)
					for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
					}
					sendCatalog(w)
					return
				}
				if r.URL.Path != "/openapi/ai-share/query" || r.Header.Get("X-BI-CLI-Preflight") != "" {
					t.Error("unexpected query")
					w.WriteHeader(400)
					return
				}
				defer active.Add(-1)
				index := queries.Add(1)
				entered <- struct{}{}
				<-barrier
				if tc.status != 200 {
					delay := 30
					if stagger {
						time.Sleep(time.Duration(index-1) * 12 * time.Millisecond)
						delay = 60 + int(index)
					}
					w.Header().Set("Retry-After", strconv.Itoa(delay))
					w.WriteHeader(tc.status)
					fmt.Fprintf(w, `{"error":{"code":"%s"}}`, tc.want)
					return
				}
				fmt.Fprint(w, `{"ok":true,"schemaVersion":"1.0","dataset":"realtime","filters":{"month":"2026-11","storeIds":["10000000-0000-4000-8000-000000000002"]},"rowCount":0,"rows":[],"summary":{}}`)
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			defer resume()
			cmds := make([]*exec.Cmd, total)
			output := make([]bytes.Buffer, total)
			for i := range cmds {
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestConcurrentReadProcesses$")
				cmd.Env = append(os.Environ(), "LAICAI_TEST_GATE_URL="+srv.URL, "LAICAI_TEST_GATE_CODE="+tc.want)
				cmd.Stdout, cmd.Stderr = &output[i], &output[i]
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				cmds[i] = cmd
			}
			for i := 0; i < maxReads; i++ {
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal("four query slots did not fill")
				}
			}
			// Even a parent with a completely empty Go semaphore is held back.
			release, waited, err := readSlot(ctx, 75*time.Millisecond)
			if release != nil {
				release()
				t.Fatal("fifth process escaped gate")
			}
			assertProblem(t, err, "READ_QUEUE_FULL")
			if !waited || err.(*Problem).Recovery.HTTPStatus != 0 || !err.(*Problem).Recovery.Local {
				t.Fatal("incorrect local attribution")
			}
			started := time.Now()
			resume()
			local := 0
			for i, cmd := range cmds {
				if err := cmd.Wait(); err != nil {
					t.Errorf("child %d failed", i)
				}
				for _, line := range strings.Split(output[i].String(), "\n") {
					if strings.HasPrefix(line, "PAUSE ") {
						t.Logf("%s", line)
					}
				}
				if strings.Contains(output[i].String(), "stopped locally") {
					local++
				}
			}
			want := int32(total)
			if tc.status != 200 {
				want = maxReads
			}
			t.Logf("offered=%d schema=%d query=%d peak=%d local=%d", total, schemas.Load(), queries.Load(), peak.Load(), local)
			if peak.Load() != maxReads || active.Load() != 0 || schemas.Load() != want || queries.Load() != want || local != total-int(want) {
				t.Fatal("wrong admission, repeated request or missed pause")
			}
			if stagger && tc.status != 200 {
				p := loadPause(pausePath(), time.Now())
				if p.Code != tc.want || p.Until < started.Add((60+maxReads)*time.Second).UnixMilli() {
					t.Fatal("longest pause not preserved")
				}
			}
			for i := 0; i < maxReads; i++ {
				info, err := os.Stat(pausePath() + ".slot-" + strconv.Itoa(i))
				if err != nil || info.Size() != 0 {
					t.Fatal("slot contains data")
				}
			}
		})
	}
}

// Model a peer between receiving a limiting response and publishing the
// pause. A missing record is not permission to read while a writer is active.
func TestReadDuringPausePublication(t *testing.T) {
	var requests atomic.Int32
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		sendCatalog(w)
	})
	saveTestReader(t, c)
	if err := os.MkdirAll(filepath.Dir(pausePath()), 0700); err != nil {
		t.Fatal(err)
	}
	writer := flock.New(pausePath() + ".lock")
	if locked, err := writer.TryLock(); err != nil || !locked {
		t.Fatalf("hold pause writer: %v", err)
	}
	defer writer.Unlock()

	_, err := c.Schema(t.Context())
	if n := requests.Load(); n != 0 {
		t.Fatalf("sent %d catalog request(s) while pause writer held the lock", n)
	}
	assertProblem(t, err, "READ_GATE_UNAVAILABLE")
	if p, ok := err.(*Problem); !ok || p.Recovery == nil || !p.Recovery.Local || p.Recovery.HTTPStatus != 0 {
		t.Fatal("lock contention must be reported as local, not a server response")
	}
	if err := writer.Unlock(); err != nil {
		t.Fatal(err)
	}
	if !savePause(newProblem(6, "RATE_LIMITED", "limit").withRecovery(429, "wait", 30), time.Now(), 0) {
		t.Fatal("failed to publish pause")
	}
	_, err = c.Schema(t.Context())
	assertProblem(t, err, "RATE_LIMITED")
	if requests.Load() != 0 {
		t.Fatal("ignored published pause")
	}
}

func TestReadGateRecoversAfterInterruptedProcess(t *testing.T) {
	if os.Getenv("LAICAI_TEST_GATE_CRASH") == "1" {
		for i := 0; i < maxReads; i++ {
			if _, _, err := readSlot(context.Background(), time.Second); err != nil {
				t.Fatal(err)
			}
		}
		os.Exit(27) // Deliberately skip unlock in this subprocess only.
	}
	isolatedReadHome(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReadGateRecoversAfterInterruptedProcess$")
	cmd.Env = append(os.Environ(), "LAICAI_TEST_GATE_CRASH=1")
	if err := cmd.Run(); err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 27 {
		t.Fatal("interruption fixture failed")
	}
	for i := 0; i < maxReads; i++ {
		unlock, _, err := readSlot(ctx, 200*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
	}
}

func TestReadAdmissionFailuresAreLocal(t *testing.T) {
	c := clientForTest(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected HTTP") })
	saveTestReader(t, c)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.Schema(ctx)
	assertProblem(t, err, "REQUEST_CANCELLED")
	ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = c.Schema(ctx)
	assertProblem(t, err, "READ_TIMEOUT")
	if err := os.MkdirAll(filepath.Dir(pausePath()), 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxReads; i++ {
		if err := os.Mkdir(pausePath()+".slot-"+strconv.Itoa(i), 0700); err != nil {
			t.Fatal(err)
		}
	}
	_, err = c.Schema(context.Background())
	assertProblem(t, err, "READ_GATE_UNAVAILABLE")
	if len(processReads) != 0 {
		t.Fatal("slot leak")
	}
}

func TestFullCatalogAndOverviewCompatibility(t *testing.T) {
	var requests atomic.Int32
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		i := requests.Add(1)
		if r.URL.Path != "/openapi/ai-share/schema" || r.URL.RawQuery != "" {
			t.Error("unexpected request")
			w.WriteHeader(400)
			return
		}
		project := r.Header.Get("X-BI-CLI-Preflight")
		if (i <= 2 && project != "") || (i > 2 && project != "realtime") {
			t.Error("unexpected header")
		}
		// The old server ignores the hint. If access disappears on a later
		// request, never reuse the previous catalog and never send a query.
		if i == 4 {
			fmt.Fprint(w, `{"ok":true,"schemaVersion":"1.0","roleName":"店长","datasets":[{"dataset":"dishes"}],"scope":{"allowedStoreIds":[],"storeCount":0}}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"schemaVersion":"1.0","roleName":"店长","datasets":[{"dataset":"dishes"},{"dataset":"realtime","allowedParams":["month","storeIds"]}],"scope":{"allowedStoreIds":["10000000-0000-4000-8000-000000000002"],"storeCount":1}}`)
	})
	saveTestReader(t, c)
	ctx := context.Background()
	if cat, err := c.Schema(ctx); err != nil || len(cat.Datasets) != 2 {
		t.Fatal("explicit schema lost data")
	}
	if id, err := c.WhoAmI(ctx, false); err != nil || id.DatasetCount != 2 {
		t.Fatal("identity lost data")
	}
	req, _ := bi.Overview(bi.Filters{Month: "2026-11", StoreIDs: "10000000-0000-4000-8000-000000000099"})
	if _, err := c.Overview(ctx, req); err != bi.ErrScope {
		t.Fatal("full catalog scope bypassed")
	}
	if _, err := c.Overview(ctx, req); err != bi.ErrDataset || requests.Load() != 4 {
		t.Fatal("reused prior permission")
	}
}

func TestDiagnosticPressureStopsNextRead(t *testing.T) {
	for _, status := range []int{200, 402, 429, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var n atomic.Int32
			c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
				n.Add(1)
				if r.URL.Path != "/openapi/ai-share/ping" || r.Header.Get("X-BI-CLI-Preflight") != "" || r.Header.Get("X-BI-Share-Token") != "" {
					t.Error("unexpected catalog request or token in ping")
				}
				w.Header().Set("Retry-After", "90")
				w.WriteHeader(status)
				if status == 200 {
					rememberPause(newProblem(6, "RATE_LIMITED", "limit").withRecovery(429, "wait", 90), time.Now())
					fmt.Fprint(w, `{"ok":true,"enabled":true}`)
				}
			})
			saveTestReader(t, c)
			_, err := c.WhoAmI(context.Background(), true)
			code := map[int]string{200: "RATE_LIMITED", 402: "PAYMENT_REQUIRED", 429: "RATE_LIMITED", 503: "BI_UNAVAILABLE"}[status]
			assertProblem(t, err, code)
			_, err = c.Schema(context.Background())
			assertProblem(t, err, code)
			if n.Load() != 1 || !err.(*Problem).Recovery.Local || pauseAt(time.Now().Add(85*time.Second)) == nil {
				t.Fatal("missed shared hold")
			}
		})
	}
}

func TestConcurrentManualPauseTakesPriority(t *testing.T) {
	for _, manualFirst := range []bool{true, false} {
		isolatedReadHome(t)
		now := time.Now()
		manual := newProblem(6, "PAYMENT_REQUIRED", "manual").withRecovery(402, "contact_admin", 0)
		wait := newProblem(6, "RATE_LIMITED", "limit").withRecovery(429, "wait", 90)
		if manualFirst {
			rememberPause(manual, now)
			rememberPause(wait, now)
		} else {
			rememberPause(wait, now)
			rememberPause(manual, now)
		}
		p := pauseAt(now.Add(85 * time.Second))
		if p == nil || p.Code != "PAYMENT_REQUIRED" || p.Recovery.Action != "contact_admin" || pauseAt(now.Add(91*time.Second)) != nil {
			t.Fatal("lost manual advice or deadline")
		}
	}
}

// A blocked command must neither use an expired credential nor silently switch
// to the next user. The first vault load is private to the arriving command.
type watchedReadVault struct {
	systemVault
	loaded chan struct{}
	once   sync.Once
}

func (v *watchedReadVault) load(slot string) (*credential, error) {
	a, err := v.systemVault.load(slot)
	if slot == current {
		v.once.Do(func() { close(v.loaded) })
	}
	return a, err
}

func TestQueuedReadRechecksLoginAndCooldown(t *testing.T) {
	for _, code := range []string{"AUTH_CHANGED", "SHARE_EXPIRED", "LOGIN_REQUIRED", "RATE_LIMITED"} {
		t.Run(code, func(t *testing.T) {
			c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/openapi/ai-share/revoke" {
					t.Error("queued read sent stale credentials")
				}
				fmt.Fprint(w, `{"ok":true,"revoked":true}`)
			})
			saveTestReader(t, c)
			store := &watchedReadVault{loaded: make(chan struct{})}
			c.store = store
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var openSlot func()
			for i := 0; i < maxReads; i++ {
				release, _, err := readSlot(ctx, time.Second)
				if err != nil {
					t.Fatal(err)
				}
				openSlot = sync.OnceFunc(release)
				defer openSlot()
			}
			errs := make(chan error, 1)
			go func() { _, err := c.Schema(ctx); errs <- err }()
			select {
			case <-store.loaded:
			case <-ctx.Done():
				t.Fatal("first load timed out")
			}
			// Hold all four slots through the first local admission check.
			<-time.After(30 * time.Millisecond)
			switch code {
			case "LOGIN_REQUIRED":
				if _, err := c.Logout(ctx, false); err != nil {
					t.Fatal(err)
				}
			case "RATE_LIMITED":
				rememberPause(newProblem(6, code, "limit").withRecovery(429, "wait", 30), time.Now())
			default:
				changed := testLogin()
				changed.Activation = ""
				if code == "SHARE_EXPIRED" {
					changed.ExpiresAt = time.Now().Add(-time.Minute)
				} else {
					changed.GrantID = "10000000-0000-4000-8000-000000000088"
					changed.Token = strings.Repeat("b", 64)
				}
				if err := store.save(current, &changed); err != nil {
					t.Fatal(err)
				}
			}
			openSlot()
			select {
			case err := <-errs:
				assertProblem(t, err, code)
			case <-ctx.Done():
				t.Fatal("read never completed")
			}
		})
	}
}
