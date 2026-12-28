package desktop

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zalando/go-keyring"
)

// Return the server's advice without a network goroutine or wall-clock timers.
type pauseResponse struct {
	status int
	code   string
	calls  int
}

func (p *pauseResponse) RoundTrip(*http.Request) (*http.Response, error) {
	p.calls++
	w := httptest.NewRecorder()
	w.Header().Set("Retry-After", "30")
	w.WriteHeader(p.status)
	fmt.Fprintf(w, `{"error":{"code":"%s"}}`, p.code)
	return w.Result(), nil
}

func TestWindowsPauseFileInUse(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		code   string
		held   bool
	}{
		{"rate_limited", 429, "RATE_LIMITED", false},
		{"query_busy", 503, "BI_QUERY_BUSY", false},
		{"still_in_use", 429, "RATE_LIMITED", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolatedReadHome(t)
			keyring.MockInit()
			t.Cleanup(keyring.MockInit)
			synctest.Test(t, func(t *testing.T) {
				reply := &pauseResponse{status: tc.status, code: tc.code}
				c := &Client{server: fixedGateway("https://example.invalid"), store: systemVault{}}
				c.server.http.Transport = reply
				saveTestReader(t, c)
				// A real Windows read handle prevents replacement, but not shared reads.
				path := pausePath()
				old := []byte(`{"code":"RATE_LIMITED","httpStatus":429,"untilMs":1}`)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, old, 0600); err != nil {
					t.Fatal(err)
				}
				f, err := os.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				closeFile := sync.OnceFunc(func() {
					if err := f.Close(); err != nil {
						t.Error(err)
					}
				})
				defer closeFile()
				if !tc.held {
					// The test clock advances only when replacement backs off.
					time.AfterFunc(time.Millisecond, closeFile)
				}
				start := time.Now()
				_, err = c.Schema(t.Context())
				p, ok := err.(*Problem)
				if !ok || p.Code != tc.code || p.Recovery == nil {
					t.Fatalf("unexpected response: %v", err)
				}
				r := p.Recovery
				if r.HTTPStatus != tc.status || r.Stage != "schema" || r.Local || r.RetryAfterSeconds != 30 || r.PauseNotShared != tc.held || reply.calls != 1 {
					t.Fatalf("lost server advice or repeated request: %+v calls=%d", r, reply.calls)
				}
				if files, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".read-pause-*")); err != nil || len(files) != 0 {
					t.Fatal("temporary pause file left behind")
				}
				if tc.held {
					got, err := os.ReadFile(path)
					if err != nil || !bytes.Equal(got, old) || time.Since(start) != 35*time.Millisecond {
						t.Fatal("damaged old record or exceeded retry budget")
					}
					closeFile()
					if !savePause(p, start, 0) {
						t.Fatal("could not save after release")
					}
					return
				}
				if time.Since(start) != 5*time.Millisecond || loadPause(path, time.Now()).Until != start.Add(30*time.Second).UnixMilli() {
					t.Fatal("missed first retry or changed deadline")
				}
				_, err = c.Schema(t.Context())
				p, ok = err.(*Problem)
				if !ok || p.Code != tc.code || p.Recovery == nil || !p.Recovery.Local || reply.calls != 1 {
					t.Fatal("next read was not stopped locally")
				}
			})
		})
	}
}
