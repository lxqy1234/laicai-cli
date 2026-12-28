package desktop

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func testDeviceKey(t *testing.T) string {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(key)
}

func testDeviceCipher(t *testing.T, key string) cipher.AEAD {
	t.Helper()
	rawKey, err := base64.RawURLEncoding.DecodeString(key)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(rawKey)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return gcm
}

// Open the wire format with the explicit nonce API, independently of the
// random-nonce sealer. The operation excludes the application prefix and query.
func openDevice(t *testing.T, key, header, operation string, want deviceReport) []byte {
	t.Helper()
	gcm := testDeviceCipher(t, key)
	version := "v2"
	if want.Arch != "" {
		version = "v2.1"
	}
	encoded, ok := strings.CutPrefix(header, version+".")
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if !ok || err != nil || len(raw) < 12+16 || len(header) > 512 {
		t.Fatal("missing or malformed encrypted device report")
	}
	nonce, sealed := raw[:12], raw[12:]
	aad := []byte("laicai-cli/device/" + version + "/" + operation)
	plain, err := gcm.Open(nil, nonce, sealed, aad)
	var got deviceReport
	if err != nil || json.Unmarshal(plain, &got) != nil || got != want {
		t.Fatal("report did not match this grant and operation")
	}
	if _, err := gcm.Open(nil, nonce, sealed, []byte("laicai-cli/device/"+version+"/"+operation+"-other")); err == nil {
		t.Fatal("report opened for another operation")
	}
	if _, err := testDeviceCipher(t, testDeviceKey(t)).Open(nil, nonce, sealed, aad); err == nil {
		t.Fatal("report opened for another grant")
	}
	return nonce
}

func TestDeviceReportUsesOneActiveInterfaceAndNeverInventsAMAC(t *testing.T) {
	valid := net.HardwareAddr{2, 1, 2, 3, 4, 5}
	preferred := net.Interface{Index: 4, Name: "en0", Flags: net.FlagUp, HardwareAddr: valid}
	other := net.Interface{Index: 6, Name: "en1", Flags: net.FlagUp, HardwareAddr: net.HardwareAddr{2, 2, 2, 2, 2, 2}}
	ignored := []net.Interface{
		{Index: 1, Name: "lo0", Flags: net.FlagUp | net.FlagLoopback, HardwareAddr: valid},
		{Index: 1, Name: "en2", HardwareAddr: valid},
		{Index: 1, Name: "awdl0", Flags: net.FlagUp, HardwareAddr: valid},
		{Index: 1, Name: "vEthernet", Flags: net.FlagUp, HardwareAddr: valid},
		{Index: 1, Name: "vpn", Flags: net.FlagUp | net.FlagPointToPoint, HardwareAddr: valid},
		{Index: 1, Name: "invalid", Flags: net.FlagUp, HardwareAddr: make(net.HardwareAddr, 6)},
		{Index: 1, Name: "invalid", Flags: net.FlagUp, HardwareAddr: net.HardwareAddr{1, 1, 2, 3, 4, 5}},
	}
	if d := describeDevice("bad\r\nname", "windows", ignored); d.MAC != "" || d.Name != "" {
		t.Fatal("invalid metadata must remain unavailable")
	}
	for _, list := range [][]net.Interface{{preferred, other}, append(ignored, other, preferred)} {
		r := describeDevice("门店工作机 .local", "darwin", list)
		if r.Name != "门店工作机" || r.MAC != valid.String() || r.OS != "darwin" {
			t.Fatal("unexpected primary interface or machine label")
		}
	}
}

func TestApprovedDeviceHeaderIsOnlyForTheFiveBIEndpoints(t *testing.T) {
	// Synthetic source only: neither the test nor its logs read real device identifiers.
	report := deviceReport{
		Name: "验收设备", MAC: "02:00:00:00:12:34", OS: "darwin", Arch: "arm64",
		Instance: "AQIDBAUGBwgJCgsMDQ4PEA", Environment: "desktop", Version: "2.1.0-dev.1",
	}
	calls := 0
	device := func(notice string) deviceReport {
		if notice != "v2.1" {
			t.Fatal("device provider missing extended consent")
		}
		calls++
		return report
	}
	ctx := context.Background()
	seen := make(chan string, 8)
	key := testDeviceKey(t)
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		headers, _ := json.Marshal(r.Header)
		for _, secret := range []string{key, report.Name, report.MAC, report.Instance} {
			if strings.Contains(r.URL.RequestURI(), secret) || bytes.Contains(headers, []byte(secret)) {
				t.Error("device or audit key was sent in clear text")
			}
		}
		if strings.HasSuffix(r.URL.Path, "/openapi/ai-share/ping") && r.Header.Get("X-BI-Share-Token") != "" {
			t.Error("health probes must not receive personal tokens")
		}
		seen <- r.Header.Get("X-BI-CLI-Device")
		io.WriteString(w, "{}")
	})
	c.server.base += "/app/test"
	c.server.device = device
	login := testLogin()
	login.DeviceAudit, login.DeviceKey = "v2.1", key
	operations := []string{"ping", "schema", "query?dataset=realtime", "activate", "revoke", "query?dataset=realtime"}
	var previousNonce []byte
	for _, path := range operations {
		if err := c.server.send(ctx, &login, "/openapi/ai-share/"+path, &struct{}{}); err != nil {
			t.Fatal(err)
		}
		header := <-seen
		op, _, _ := strings.Cut(path, "?")
		nonce := openDevice(t, key, header, op, report)
		if op == "query" {
			if bytes.Equal(nonce, previousNonce) {
				t.Fatal("repeated query reused a device nonce")
			}
			previousNonce = nonce
		}
	}
	if err := c.server.send(ctx, &login, "/releases/latest", &struct{}{}); err == nil || calls != len(operations) {
		t.Fatal("metadata was sampled outside BI")
	}
	var redirected atomic.Bool
	dst := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected.Store(true) }))
	defer dst.Close()
	hop := clientForTest(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dst.URL, 302) })
	hop.server.device = device
	assertProblem(t, hop.server.send(ctx, &login, "/openapi/ai-share/schema", &struct{}{}), "REDIRECT_BLOCKED")
	if redirected.Load() {
		t.Fatal("followed device redirect")
	}
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-BI-CLI-Device") != "" {
			t.Error("unprotected device")
		}
		io.WriteString(w, "{}")
	}))
	defer plain.Close()
	local := fixedGateway(plain.URL)
	local.device = device
	if err := local.send(ctx, &login, "/openapi/ai-share/ping", &struct{}{}); err != nil || calls != len(operations)+1 {
		t.Fatal("the device provider must not run over plain HTTP")
	}
}

func TestDeviceNoticeLimitsFieldsAndHeaderSize(t *testing.T) {
	key := testDeviceKey(t)
	login := credential{DeviceKey: key, DeviceAudit: "v2.1"}
	report := deviceReport{
		Name: "甲" + strings.Repeat("𠀀", 63), MAC: "02:00:00:00:12:34", OS: "windows",
		Instance: "AQIDBAUGBwgJCgsMDQ4PEA", Arch: "amd64", Environment: "container",
		Version: "2.999999.999999-dev.999999",
	}
	g := gateway{device: func(string) deviceReport { return report }}
	header := g.deviceHeader(login.auditKey(), "activate", login.DeviceAudit)
	want := report
	want.Name = "甲" + strings.Repeat("𠀀", 44)
	openDevice(t, key, header, "activate", want)

	// A v2 grant must not opt in via a binary upgrade or an over-eager provider.
	login.DeviceAudit = "v2"
	header = g.deviceHeader(login.auditKey(), "activate", login.DeviceAudit)
	openDevice(t, key, header, "activate", deviceReport{Name: report.Name, MAC: report.MAC, OS: report.OS})

	login.DeviceAudit = "v2.1"
	report.Name, report.MAC, report.Instance = "", "", ""
	header = g.deviceHeader(login.auditKey(), "query", login.DeviceAudit)
	openDevice(t, key, header, "query", report)
	report.Version = strings.Repeat("x", 512)
	if g.deviceHeader(login.auditKey(), "revoke", login.DeviceAudit) != "" {
		t.Fatal("oversized reports must be omitted")
	}
}

func TestMissingConsentOrInvalidDeviceKeyNeverSamples(t *testing.T) {
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-BI-CLI-Device") != "" {
			t.Error("unapproved device header")
		}
		sendCatalog(w)
	})
	c.server.device = func(string) deviceReport {
		t.Fatal("collected device details without a usable grant-specific key")
		return deviceReport{}
	}
	login := testLogin()
	key := testDeviceKey(t)
	for _, tc := range []struct{ version, key string }{
		{"", ""}, {"", key}, {"v1", key}, {"v3", key}, {"v2", ""}, {"v2.1", ""}, {"v2.1", key + "="},
		{"v2", "a"}, {"v2", key + "="}, {"v2", key + "\n"}, {"v2", strings.Repeat("A", 42) + "B"},
		{"v2", key[:22]}, {"v2", key[:32]}, {"v2", key[:40] + "!!!"},
	} {
		login.DeviceAudit, login.DeviceKey = tc.version, tc.key
		if _, err := c.server.catalog(t.Context(), &login); err != nil {
			t.Fatal("unavailable audit must not break a valid login", err)
		}
	}
}

func TestDeviceAuditRefreshKeepsOriginalConsent(t *testing.T) {
	for _, originalVersion := range []string{"", "v1", "v2", "v2.1"} {
		t.Run("original-"+originalVersion, func(t *testing.T) {
			original := testLogin()
			original.Activation = ""
			original.DeviceAudit = originalVersion
			audited := originalVersion == "v2" || originalVersion == "v2.1"
			if audited {
				original.DeviceKey = testDeviceKey(t)
			}
			report := deviceReport{Name: "测试工作机", MAC: "02:00:00:00:00:01", OS: "windows"}
			if originalVersion == "v2.1" {
				report.Arch, report.Environment, report.Version = "amd64", "desktop", "2.1.0"
			}
			seen := make(chan string, 1)
			c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
				seen <- r.Header.Get("X-BI-CLI-Device")
				sendCatalog(w)
			})
			c.server.device = func(notice string) deviceReport {
				if !audited || notice != originalVersion {
					t.Fatal("refresh cannot opt an old grant into device reporting")
				}
				return report
			}
			next := original
			next.Token, next.Gateway = "", strings.Repeat("g2", 16)
			next.DeviceAudit, next.DeviceKey = "v2", testDeviceKey(t)
			if _, err := c.accept(t.Context(), message{Kind: "refresh", credential: next}, &original); err != nil {
				t.Fatal(err)
			}
			header := <-seen
			if audited {
				openDevice(t, original.DeviceKey, header, "schema", report)
			} else if header != "" {
				t.Fatal("device header before consent")
			}
			stored, err := c.store.load(current)
			if err != nil || stored == nil || stored.Gateway != next.Gateway ||
				stored.DeviceAudit != originalVersion || stored.DeviceKey != original.DeviceKey {
				t.Fatal("gateway refresh changed the grant's device audit settings")
			}
		})
	}
}

func TestRevocationRequiresPersonalReverificationAndDeviceEchoIsRejected(t *testing.T) {
	ctx := context.Background()
	login := testLogin()
	login.DeviceAudit, login.DeviceKey = "v2", testDeviceKey(t)
	c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/openapi/ai-share/schema" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"code":"SHARE_REVOKED"}}`)
			return
		}
		if r.URL.Path == "/openapi/ai-share/revoke" {
			_ = json.NewEncoder(w).Encode(map[string]string{"echo": login.DeviceKey})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"echo": r.Header.Get("X-BI-CLI-Device")})
	})
	c.server.device = func(string) deviceReport { return deviceReport{Name: "A", MAC: "02:10:20:30:40:50", OS: "windows"} }
	err := c.server.send(ctx, &login, "/openapi/ai-share/schema", &struct{}{})
	assertProblem(t, err, "SHARE_REVOKED")
	if !strings.Contains(err.Error(), "auth login") || !strings.Contains(err.Error(), "本人") || !isInactive(err) {
		t.Fatal("revocation must require a fresh interactive login")
	}
	assertProblem(t, c.server.send(ctx, &login, "/openapi/ai-share/ping", &struct{}{}), "INVALID_RESPONSE")
	assertProblem(t, c.server.send(ctx, &login, "/openapi/ai-share/revoke", &struct{}{}), "INVALID_RESPONSE")
}
