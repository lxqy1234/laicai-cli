package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lxqy1234/laicai-cli/bootstrap"
	"github.com/lxqy1234/laicai-cli/internal/version"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (rt transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func reply(code int, location string, body []byte) *http.Response {
	h := http.Header{}
	if location != "" {
		h.Set("Location", location)
	}
	return &http.Response{StatusCode: code, Header: h, ContentLength: int64(len(body)), Body: io.NopCloser(bytes.NewReader(body))}
}

func TestReleaseRedirects(t *testing.T) {
	asset := "https://release-assets.githubusercontent.com" + assetPrefix + "f4ce-a021?temporary=1"
	for raw, ok := range map[string]bool{
		asset: true,
		releases + "download/v2.0.0/manifest.json":                             true,
		releases + "download/v2.0.0/unrelated":                                 false,
		releases + "download/../manifest.json":                                 false,
		"https://github.com/other/repo/releases/download/v2.0.0/manifest.json": false,
		"https://github.com.attacker.invalid/":                                 false,
		"https://127.0.0.1:18087":                                              false,
		strings.Replace(asset, "https:", "http:", 1):                           false,
		strings.Replace(asset, "https://", "https://user@", 1):                 false,
		strings.Replace(asset, "1506727659", "0", 1):                           false,
		strings.Replace(asset, "f4ce-a021", "other.path", 1):                   false,
		asset + "#untrusted":                                                   false,
		strings.Replace(asset, "f4ce-a021", "%2e%2e", 1):                       false,
	} {
		u, err := url.Parse(raw)
		if err != nil || allowedRedirect(u, "manifest.json") != ok {
			t.Fatalf("unexpected redirect decision for %s", raw)
		}
	}
}

func TestGitHubCheckThenDownloadWithoutAccount(t *testing.T) {
	if len(PublicKey()) != ed25519.PublicKeySize {
		t.Fatal("missing public release key")
	}
	channel := bootstrap.ManifestName(Platform())
	if channel == "" {
		g := GitHub{transportFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("contacted GitHub for an unsupported target")
			return nil, ErrNetwork
		})}
		if _, err := g.Check(t.Context()); !errors.Is(err, ErrPlatform) {
			t.Fatal(err)
		}
		return
	}
	old := bootstrap.ReleaseKey
	t.Cleanup(func() { bootstrap.ReleaseKey = old })
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	bootstrap.ReleaseKey = base64.RawURLEncoding.EncodeToString(pub)
	testFile := File{3, strings.Repeat("a", 64)}
	m := Manifest{Schema: 1, Repository: Repository, Sequence: 3, Version: "2.0.1", SkillsVersion: "2.0.0", Protocol: version.Protocol,
		Commit: strings.Repeat("a", 40), Notes: "经营概览", ExpiresAt: time.Now().Add(time.Hour),
		Bootstrap: testFile, Blocked: []string{}, Artifacts: []Artifact{{Platform(), testFile}}}
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	sig := base64.RawURLEncoding.EncodeToString(ed25519.Sign(private, body))
	meta := map[string][]byte{channel + ".json": body, channel + ".sig": []byte(sig + "\n")}
	program := assetName(Platform())
	transfers, metadata := 0, 0
	g := GitHub{transportFunc(func(req *http.Request) (*http.Response, error) {
		for _, k := range []string{"Authorization", "X-BI-Share-Token", "Cookie", "X-BI-CLI-Proof", "X-BI-CLI-Device", "Referer", "X-BI-CLI-Version"} {
			if req.Header.Get(k) != "" {
				t.Fatalf("unexpected %s", k)
			}
		}
		if req.Method != "GET" || req.Body != nil {
			t.Fatal("not a public GET")
		}
		if req.URL.Host == "github.com" {
			name := filepath.Base(req.URL.Path)
			if _, ok := meta[name]; ok && strings.Contains(req.URL.Path, "/latest/download/") {
				return reply(302, releases+"download/v2.0.1/"+name, nil), nil
			}
			if req.URL.String() != releases+"download/v2.0.1/"+name {
				t.Fatal("unpinned program URL")
			}
			return reply(302, "https://release-assets.githubusercontent.com"+assetPrefix+"aa-bb?asset="+name, nil), nil
		}
		if req.URL.Host != "release-assets.githubusercontent.com" {
			t.Fatal("untrusted host")
		}
		name := req.URL.Query().Get("asset")
		if b, ok := meta[name]; ok {
			metadata++
			return reply(200, "", b), nil
		}
		if name != program {
			t.Fatal("unexpected asset")
		}
		transfers++
		if transfers == 1 {
			return reply(403, "", nil), nil
		}
		return reply(200, "", []byte("abc")), nil
	})}
	offer, err := g.Check(t.Context())
	if err != nil || metadata != 2 || transfers != 0 || offer.Sequence != 3 {
		t.Fatalf("check: %v, %d metadata, %d downloads", err, metadata, transfers)
	}
	f, err := os.CreateTemp(t.TempDir(), "candidate-")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = g.Download(t.Context(), offer, f); err != nil || transfers != 2 {
		t.Fatal(err, transfers)
	}
	meta[channel+".sig"] = []byte(strings.Repeat("a", 86))
	if _, err = g.Check(t.Context()); !errors.Is(err, ErrInvalid) || transfers != 2 {
		t.Fatal("bad manifest accepted", err)
	}
}

func TestReleaseChannelNamesAndMissingLinuxManifest(t *testing.T) {
	for platform, channel := range map[string]string{
		"darwin-amd64": "manifest", "darwin-arm64": "manifest", "windows-amd64": "manifest",
		"linux-amd64": "manifest-linux", "linux-arm64": "", "windows-arm64": "", "linux-386": "",
	} {
		if bootstrap.ManifestName(platform) != channel {
			t.Fatalf("wrong channel for %s", platform)
		}
	}
	if assetName("windows-amd64") != "laicai-cli-windows-amd64.exe" || assetName("linux-amd64") != "laicai-cli-linux-amd64" {
		t.Fatal("platform asset name drift")
	}
	g := GitHub{transportFunc(func(*http.Request) (*http.Response, error) {
		return reply(404, "", nil), nil
	})}
	for name, want := range map[string]error{
		"manifest-linux.json": ErrPlatform, "manifest-linux.sig": ErrNetwork,
		"manifest.json": ErrNetwork, "laicai-cli-linux-amd64": ErrNetwork,
	} {
		if err := g.fetch(t.Context(), "latest/download", name, 128, io.Discard); !errors.Is(err, want) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestNetworkFailuresDoNotExposeRedirectsOrRetryIntegrityErrors(t *testing.T) {
	for _, scenario := range []string{"offline", "too large", "untrusted redirect", "expired", "missing"} {
		t.Run(scenario, func(t *testing.T) {
			calls := 0
			g := GitHub{transportFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				switch scenario {
				case "too large":
					return reply(200, "", make([]byte, 32769)), nil
				case "untrusted redirect":
					return reply(302, "https://example.invalid/private-link", nil), nil
				case "expired":
					return reply(410, "", nil), nil
				case "missing":
					return reply(404, "", nil), nil
				default:
					return nil, errors.New("private-link")
				}
			})}
			err := g.fetch(t.Context(), "latest/download", "manifest.json", 32768, io.Discard)
			want := 1
			if scenario == "offline" || scenario == "expired" {
				want = 2
			}
			if err == nil || strings.Contains(err.Error(), "private-link") || calls != want {
				t.Fatal(err, calls)
			}
		})
	}
}
