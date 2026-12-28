package desktop

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func sealDeviceChallenge(request codeStart, sign ed25519.PrivateKey, challenge message) (string, *rsa.PublicKey, error) {
	pk, err := base64.RawURLEncoding.DecodeString(request.PublicKey)
	if err != nil {
		return "", nil, err
	}
	key, err := x509.ParsePKIXPublicKey(pk)
	if err != nil {
		return "", nil, err
	}
	receiver, ok := key.(*rsa.PublicKey)
	if !ok {
		return "", nil, errors.New("expected an RSA receiver")
	}
	packet, err := testSeal(challenge, sign, receiver)
	return packet, receiver, err
}

func TestLoginWithNoBrowserUsesSignedDeviceChannel(t *testing.T) {
	public, sign, _ := ed25519.GenerateKey(rand.Reader)
	const flow = "20000000-0000-4000-8000-000000000001"
	const code = "BCDF2489"
	proof := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	login := testLogin()
	login.ExpiresAt = time.Now().UTC().Add(13 * time.Minute)
	login.DeviceAudit, login.DeviceKey = "v2.1", testDeviceKey(t)
	var issued atomic.Value
	var calls atomic.Int32
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/bi/cli/device":
			raw, _ := io.ReadAll(r.Body)
			if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" ||
				len(r.Header.Get("X-Suda-Csrf-Token")) != 26 || r.Header.Get("Cookie") != "suda-csrf-token="+r.Header.Get("X-Suda-Csrf-Token") ||
				r.Header.Get("X-BI-Share-Token") != "" || r.Header.Get("X-BI-CLI-Device") != "" ||
				bytes.Contains(raw, []byte(code)) || bytes.Contains(raw, []byte(proof)) {
				t.Error("credential or device header on pre-login request")
			}
			calls.Add(1)
			var request codeStart
			if json.Unmarshal(raw, &request) != nil {
				t.Error("invalid request")
				return
			}
			if request.Step == "start" {
				if !request.Temporary || request.Environment == "" || request.OS == "" || request.Arch == "" || request.Version == "" ||
					request.GrantID != "" || request.Replace || r.Header.Get("X-BI-CLI-Proof") != "" {
					t.Error("unexpected start metadata")
				}
				now := time.Now().Unix()
				challenge := message{Issuer: "app_17k49d85t9k", Audience: deviceAudience, Flow: flow, Issued: now, Deadline: now + 300, Kind: "device", Proof: proof, UserCode: code}
				packet, key, err := sealDeviceChallenge(request, sign, challenge)
				if err != nil {
					t.Error(err)
					return
				}
				challenge.Kind, challenge.Proof, challenge.UserCode = "issue", "", ""
				challenge.credential = login
				delivery, err := testSeal(challenge, sign, key)
				if err != nil {
					t.Error(err)
					return
				}
				issued.Store(delivery)
				_ = json.NewEncoder(w).Encode(codeReply{Phase: "challenge", Flow: flow, Sealed: packet})
				return
			}
			if request.Step != "poll" || r.Header.Get("X-BI-CLI-Proof") != proof {
				t.Error("unexpected device exchange")
				return
			}
			_ = json.NewEncoder(w).Encode(codeReply{Phase: "delivery", Sealed: issued.Load().(string)})
		case "/openapi/ai-share/activate":
			if r.Header.Get("Cookie") != "" || r.Header.Get("X-Suda-Csrf-Token") != "" {
				t.Error("pre-login CSRF token on activation")
			}
			if r.Header.Get("Authorization") != "Bearer "+login.Gateway || r.Header.Get("X-BI-CLI-Proof") != login.Activation {
				t.Error("wrong activation")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "grantId": login.GrantID, "expiresAt": login.ExpiresAt})
		case "/openapi/ai-share/schema":
			sendCatalog(w)
		case "/openapi/ai-share/revoke":
			fmt.Fprint(w, `{"ok":true,"revoked":true}`)
		default:
			t.Error("unexpected route")
		}
	})
	c.pin = public
	c.canBrowse = func() bool { return false }
	store := nativeBackend("isolated-session")
	store.temporary = true
	c.store = systemVault{choose: func() (vaultBackend, error) { return store, nil }}
	var progress bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	status, err := c.Login(ctx, false, &progress)
	if err != nil || !status.Temporary || status.Status != "verified" || calls.Load() != 2 {
		t.Fatal("device login did not activate once", err)
	}
	text := progress.String()
	if !strings.Contains(text, c.server.base+"/cli/device") || !strings.Contains(text, "BCDF-2489") {
		t.Fatal("missing trusted URL or human code")
	}
	for _, hidden := range []string{proof, login.Gateway, login.Token, login.DeviceKey, login.Activation, flow, issued.Load().(string)} {
		if strings.Contains(text, hidden) {
			t.Fatal("leaked secret on terminal")
		}
	}
	if current, err := c.Status(); err != nil || !current.Temporary || current.Status != "saved" {
		t.Fatal("short session not visible")
	}
	if _, err := c.Logout(ctx, false); err != nil {
		t.Fatal(err)
	}
	if item, err := c.latest(); err != nil || item != nil {
		t.Fatal("logout retained credentials")
	}
}

type interruptedDisplay struct{ cancel context.CancelFunc }

func (d interruptedDisplay) Write(p []byte) (int, error) {
	if d.cancel == nil {
		return 0, io.ErrClosedPipe
	}
	d.cancel() // Ctrl+C between rendering the code and the first poll.
	return len(p), nil
}

func TestDeviceLoginCancelsOnlyItsTicketWhenInterrupted(t *testing.T) {
	for _, cause := range []string{"before-start", "interrupt", "closed-terminal"} {
		t.Run(cause, func(t *testing.T) {
			public, sign, _ := ed25519.GenerateKey(rand.Reader)
			proof := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
			const flow = "20000000-0000-4000-8000-000000000002"
			var calls atomic.Int32
			c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
				var request codeStart
				if r.URL.Path != "/api/bi/cli/device" || r.Method != http.MethodPost ||
					json.NewDecoder(r.Body).Decode(&request) != nil || r.Header.Get("Authorization") != "" {
					t.Error("unexpected request on interruption")
					return
				}
				switch calls.Add(1) {
				case 1:
					if request.Step != "start" || r.Header.Get("X-BI-CLI-Proof") != "" {
						t.Error("invalid start")
					}
					now := time.Now().Unix()
					packet, _, err := sealDeviceChallenge(request, sign, message{
						Issuer: "app_17k49d85t9k", Audience: deviceAudience, Flow: flow, Kind: "device",
						Proof: proof, UserCode: "BCDF2489", Issued: now, Deadline: now + 300,
					})
					if err != nil {
						t.Error(err)
						return
					}
					_ = json.NewEncoder(w).Encode(codeReply{Phase: "challenge", Flow: flow, Sealed: packet})
				case 2:
					if request.Step != "cancel" || r.Header.Get("X-BI-CLI-Proof") != proof {
						t.Error("missing proof-bound cancellation")
					}
					fmt.Fprint(w, `{"phase":"cancelled"}`)
				default:
					t.Error("polled or reissued an interrupted ticket")
				}
			})
			c.pin = public
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			writer := interruptedDisplay{cancel}
			want := int32(2)
			switch cause {
			case "before-start":
				cancel()
				want = 0
			case "closed-terminal":
				writer.cancel = nil
			}
			_, err := c.LoginDevice(ctx, false, writer)
			assertProblem(t, err, "CANCELLED")
			if calls.Load() != want {
				t.Errorf("calls = %d, want %d", calls.Load(), want)
			}
			if status, err := c.Status(); err != nil || status.Status != "not_connected" {
				t.Fatal("interrupted login created a credential")
			}
		})
	}
}

func TestDeviceLoginDoesNotPrintACodeIntoARedirectedFile(t *testing.T) {
	c := clientForTest(t, func(http.ResponseWriter, *http.Request) { t.Error("login started without a user terminal") })
	f, err := os.Create(filepath.Join(t.TempDir(), "terminal.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	_, err = c.LoginDevice(t.Context(), false, f)
	assertProblem(t, err, "INTERACTIVE_REQUIRED")
	if strings.Contains(err.Error(), "--device-code") || !strings.Contains(err.Error(), "经营 BI 网页") {
		t.Fatal("redirected login should refer to the supported browser flow")
	}
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	_, err = c.LoginDevice(t.Context(), false, null)
	assertProblem(t, err, "INTERACTIVE_REQUIRED")
	if info, _ := f.Stat(); info.Size() != 0 {
		t.Fatal("wrote login to redirected file")
	}
}

func TestDevicePollBacksOffAndReusesOnlyLostAttempt(t *testing.T) {
	var count atomic.Int32
	var attempt atomic.Value
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		var step codeStep
		if json.NewDecoder(r.Body).Decode(&step) != nil || step.Step != "poll" || len(step.Attempt) != 26 {
			t.Error("invalid poll attempt")
		}
		switch count.Add(1) {
		case 1:
			attempt.Store(step.Attempt)
			w.Header().Set("Retry-After", "13")
			w.WriteHeader(429)
		case 2:
			if step.Attempt != attempt.Load() {
				t.Error("changed attempt during throttling")
			}
			w.Header().Set("Content-Length", "50")
			fmt.Fprint(w, "cut")
		case 3:
			if step.Attempt != attempt.Load() {
				t.Error("lost-response retry changed its ID")
			}
			w.Header().Set("Retry-After", "18")
			w.WriteHeader(503)
			fmt.Fprint(w, `{"error":{"code":"CLI_DEVICE_UNAVAILABLE"}}`)
		case 4:
			if step.Attempt != attempt.Load() {
				t.Error("storage recovery changed the pending attempt")
			}
			fmt.Fprint(w, `{"phase":"waiting"}`)
		case 5:
			if step.Attempt == attempt.Load() {
				t.Error("successful poll must retire the attempt")
			}
			fmt.Fprint(w, `{"phase":"delivery","sealed":"receipt"}`)
		default:
			t.Error("extra poll")
		}
	})
	var delays []time.Duration
	receipt, err := c.server.pollDevice(t.Context(), "synthetic", func(_ context.Context, d time.Duration) error { delays = append(delays, d/time.Second); return nil })
	if err != nil || receipt != "receipt" || !slices.Equal(delays, []time.Duration{5, 13, 26, 18, 10}) {
		t.Fatal("poll backoff did not respect Retry-After", err, delays)
	}
}

func TestDevicePollStopsOnTerminalSignals(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, code string
	}{
		{401, "", "DEVICE_CODE_UNAVAILABLE"}, {302, "", "DEVICE_CODE_UNAVAILABLE"}, {403, "", "DEVICE_CODE_UNAVAILABLE"}, {404, "", "DEVICE_CODE_UNAVAILABLE"},
		{200, `{"phase":"cancelled"}`, "CANCELLED"}, {200, "<html>private-response</html>", "DEVICE_CODE_UNAVAILABLE"}, {200, "{", "INVALID_RESPONSE"},
		{410, `{"error":{"code":"CLI_PAIR_EXPIRED"}}`, "PAIR_EXPIRED"},
		{402, "", "PAYMENT_REQUIRED"}, {503, `{"error":{"code":"CLI_PAIR_UNAVAILABLE"}}`, "CLI_PAIR_UNAVAILABLE"},
		{403, `{"error":{"code":"CLI_VERSION_UNSUPPORTED"}}`, "CLI_VERSION_UNSUPPORTED"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			var n atomic.Int32
			c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
				if n.Add(1) != 1 {
					t.Error("followed a redirect or replayed an error")
				}
				w.Header().Set("Location", "/other-origin")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			_, err := c.server.pollDevice(t.Context(), "synthetic", func(context.Context, time.Duration) error {
				if n.Load() > 0 {
					return context.Canceled
				}
				return nil
			})
			assertProblem(t, err, tc.code)
			if strings.Contains(err.Error(), "private-response") {
				t.Error("echoed a gateway body")
			}
		})
	}
	for _, expired := range []bool{false, true} {
		c := clientForTest(t, func(http.ResponseWriter, *http.Request) { t.Error("polled after local cancellation") })
		ctx, cancel := context.WithCancel(t.Context())
		if expired {
			cancel()
			ctx, cancel = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		}
		cancel()
		_, err := c.server.pollDevice(ctx, "synthetic", waitForPoll)
		want := deviceCancelled
		if expired {
			want = stale
		}
		if !errors.Is(err, want) {
			t.Fatal("wrong cancellation outcome", err)
		}
	}
}

func TestDesktopWithNoWorkingBrowserFallsBackBeforeConsent(t *testing.T) {
	var starts atomic.Int32
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/bi/cli/device" || r.Method != http.MethodPost ||
			r.Header.Get("X-BI-CLI-Proof") != "" || starts.Add(1) != 1 {
			t.Error("unexpected request while falling back")
		}
		w.WriteHeader(http.StatusForbidden)
	})
	c.canBrowse = func() bool { return true }
	c.open = func(string) error { return errors.New("no browser configured") }
	var log bytes.Buffer
	_, err := c.Login(t.Context(), false, &log)
	assertProblem(t, err, "DEVICE_CODE_UNAVAILABLE")
	if starts.Load() != 1 || !strings.Contains(log.String(), "原配对号已作废") {
		t.Fatal("missing fallback or invalidation notice")
	}
	if strings.Contains(log.String(), "改用设备码登录") || !strings.Contains(err.Error(), "经营 BI 网页") {
		t.Fatal("failed fallback must not recommend an unavailable device login")
	}
	if s, err := c.Status(); err != nil || s.Status != "not_connected" {
		t.Fatal("private entry refusal must not leave a login")
	}
}

func TestDeviceMessagesAreNotLoopbackDeliveries(t *testing.T) {
	c := clientForTest(t, func(http.ResponseWriter, *http.Request) { t.Error("invalid envelope made a network request") })
	public, sign, _ := ed25519.GenerateKey(rand.Reader)
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatal(err)
	}
	c.pin = public
	r := receiver{client: c, key: key, flow: "10000000-0000-4000-8000-000000000001"}
	now := time.Now().Unix()
	m := message{Issuer: "app_17k49d85t9k", Audience: deviceAudience, Flow: r.flow, Issued: now, Deadline: now + 300, Kind: "device"}
	for _, change := range []func(*message){
		func(v *message) { v.Audience = "laicai-cli-v2" }, func(v *message) { v.Port = 12345 }, func(v *message) { v.Flow = "other" },
		func(v *message) { v.Deadline = now - 1 }, func(v *message) { v.Deadline = now + 301 },
	} {
		bad := m
		change(&bad)
		sealed, err := testSeal(bad, sign, &key.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = r.unpack(sealed); !errors.Is(err, invalidPair) {
			t.Error("invalid audience, receiver or lifetime accepted")
		}
	}
}
