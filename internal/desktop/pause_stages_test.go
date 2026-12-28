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
	"regexp"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Only used by a fresh, single-request child process. Do not print anything
// while it holds a slot or lock, or record raw errors, paths or requests.
func captureStages() func() {
	type event struct {
		stage       string
		at, elapsed int64
		err         error
	}
	events := make([]event, 0, 40)
	pauseEvent = func(stage string, at time.Time, err error) {
		events = append(events, event{stage, at.UnixMicro(), time.Since(at).Microseconds(), err})
	}
	return func() {
		for _, e := range events {
			code := "OK"
			var errno syscall.Errno
			switch {
			case errors.Is(e.err, context.DeadlineExceeded):
				code = "TIMEOUT"
			case errors.As(e.err, &errno):
				code = strconv.Itoa(int(errno))
			case e.err != nil:
				code = "OTHER"
			}
			fmt.Printf("MARK %s %d %d %s\n", e.stage, e.at, e.elapsed, code)
		}
	}
}

var stageLine = regexp.MustCompile("(?m)^MARK ([a-z0-9]+ [0-9]+ [0-9]+ [A-Z0-9]+)\\r?$")

func reportStages(t *testing.T, id string, out []byte) {
	for _, m := range stageLine.FindAllSubmatch(out, -1) {
		t.Logf("TRACE %s %s", id, m[1])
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
				reportStages(t, strconv.Itoa(i), out)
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
