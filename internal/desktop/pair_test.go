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
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

func testSeal(m message, sign ed25519.PrivateKey, public *rsa.PublicKey) (string, error) {
	payload, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: sign}, (&jose.SignerOptions{}).WithType("laicai-cli-v2+jwt"))
	if err != nil {
		return "", err
	}
	signed, err := signer.Sign(payload)
	if err != nil {
		return "", err
	}
	compact, err := signed.CompactSerialize()
	if err != nil {
		return "", err
	}
	encryptor, err := jose.NewEncrypter(jose.A256GCM, jose.Recipient{Algorithm: jose.RSA_OAEP_256, Key: public},
		(&jose.EncrypterOptions{}).WithContentType("JWT"))
	if err != nil {
		return "", err
	}
	packet, err := encryptor.Encrypt([]byte(compact))
	if err != nil {
		return "", err
	}
	return packet.CompactSerialize()
}

func TestDecliningPairNumberDoesNotOpenBrowser(t *testing.T) {
	c := clientForTest(t, func(http.ResponseWriter, *http.Request) {
		t.Error("cancellation sent a request")
	})
	c.open = func(string) error {
		t.Fatal("browser opened before pair number was confirmed")
		return nil
	}
	r, w := io.Pipe()
	_ = r.CloseWithError(context.Canceled)
	defer w.Close()
	_, err := c.Login(t.Context(), false, w)
	assertProblem(t, err, "CANCELLED")
	if status, err := c.Status(); err != nil || status.Status != "not_connected" {
		t.Fatal("cancellation created a grant")
	}
}

func TestBrowserCallback(t *testing.T) {
	for _, action := range []string{"issue", "cancel"} {
		t.Run(action, func(t *testing.T) {
			var statusLog bytes.Buffer
			login := testLogin()
			login.DeviceAudit, login.DeviceKey = "v2", testDeviceKey(t)
			c := clientForTest(t, func(w http.ResponseWriter, r *http.Request) {
				if action == "cancel" {
					t.Error("cancel made a network request")
				}
				switch r.URL.Path {
				case "/openapi/ai-share/activate":
					if r.Header.Get("X-BI-Share-Token") != login.Token ||
						r.Header.Get("X-BI-CLI-Proof") != login.Activation {
						t.Error("invalid activation")
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "grantId": login.GrantID, "expiresAt": login.ExpiresAt})
				case "/openapi/ai-share/schema":
					sendCatalog(w)
				default:
					t.Error("unexpected request")
				}
			})
			public, sign, _ := ed25519.GenerateKey(rand.Reader)
			_, other, _ := ed25519.GenerateKey(rand.Reader)
			c.pin = public
			c.open = func(target string) error {
				u, err := url.Parse(target)
				if err != nil || u.RawQuery != "" || u.Path != "/cli/authorize" || !strings.HasPrefix(target, c.server.base+"/") {
					t.Fatal("unexpected browser target")
				}
				params, err := url.ParseQuery(u.Fragment)
				if err != nil {
					t.Fatal("invalid fragment")
				}
				flow := params.Get("flow")
				if !validID.MatchString(flow) || !strings.Contains(statusLog.String(), strings.ToUpper(flow[0:3]+"-"+flow[3:6])) {
					t.Fatal("wrong pairing ID")
				}
				port, _ := strconv.Atoi(params.Get("port"))
				spki, _ := base64.RawURLEncoding.DecodeString(params.Get("pk"))
				key, err := x509.ParsePKIXPublicKey(spki)
				if err != nil {
					t.Fatal(err)
				}
				receiver := key.(*rsa.PublicKey)
				if receiver.N.BitLen() != 3072 {
					t.Fatal("unexpected receiver type")
				}
				callback := "http://127.0.0.1:" + strconv.Itoa(port) + "/receive/" + flow
				client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
				post := func(packet, origin string, status int) string {
					t.Helper()
					req, _ := http.NewRequest("POST", callback, strings.NewReader(url.Values{"sealed": {packet}}.Encode()))
					req.Header.Set("Origin", origin)
					req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					resp, err := client.Do(req)
					if err != nil {
						t.Fatal("local POST failed")
					}
					defer resp.Body.Close()
					b, _ := io.ReadAll(resp.Body)
					if resp.StatusCode != status || resp.Header.Get("Cache-Control") != "no-store" {
						t.Fatalf("got status %d, want %d", resp.StatusCode, status)
					}
					returned := resp.Header.Get("Location")
					for _, secret := range []string{login.Token, login.Activation, login.Gateway, login.DeviceKey} {
						if strings.Contains(string(b)+returned+target, secret) {
							t.Fatal("secret in public response")
						}
					}
					return returned
				}
				seal := func(m message, secret ed25519.PrivateKey) string {
					s, err := testSeal(m, secret, receiver)
					if err != nil {
						t.Fatal(err)
					}
					return s
				}
				now := time.Now().Unix()
				challenge := message{Issuer: "app_17k49d85t9k", Audience: "laicai-cli-v2", Flow: flow, Port: port, Kind: "challenge", Issued: now, Deadline: now + 120, Proof: strings.Repeat("c", 43)}
				final := challenge
				final.Kind = action
				final.Proof = ""
				if action == "issue" {
					final.credential = login
				}
				sealed := seal(challenge, sign)
				post(sealed, "https://other.invalid", 400)
				post(seal(challenge, other), "null", 400)
				post(seal(final, sign), "null", 400)
				wrong := challenge
				wrong.Flow = "10000000-0000-4000-8000-000000000003"
				post(seal(wrong, sign), "null", 400)
				wrong = challenge
				wrong.Port++
				post(seal(wrong, sign), "null", 400)
				wrong = challenge
				wrong.Deadline = now - 1
				post(seal(wrong, sign), "null", 400)
				location := post(sealed, "null", 303)
				if location != c.server.base+"/cli/authorize#flow="+flow+"&proof="+challenge.Proof {
					t.Fatal("bad proof exchange")
				}
				post(sealed, "null", 400)
				post("corrupted", "null", 400)
				post(seal(final, sign), "null", 200)
				post(seal(final, sign), "null", 400)
				return nil
			}
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			result, err := c.Login(ctx, false, &statusLog)
			if action == "issue" {
				if err != nil || result.Status != "verified" {
					t.Fatal("failed authorization", err)
				}
				stored, err := c.store.load(current)
				if err != nil || stored == nil || stored.DeviceAudit != "v2" || stored.DeviceKey != login.DeviceKey {
					t.Fatal("signed device audit key was not promoted with the grant")
				}
			} else {
				assertProblem(t, err, "CANCELLED")
				if a, _ := c.store.load(current); a != nil {
					t.Fatal("saved on cancellation")
				}
			}
			output := fmt.Sprint(statusLog.String(), result)
			if strings.Contains(output, login.Token) || strings.Contains(output, login.DeviceKey) {
				t.Fatal("terminal output contained a credential")
			}
		})
	}
}
