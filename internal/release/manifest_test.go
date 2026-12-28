package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lxqy1234/laicai-cli/internal/version"
)

func TestSignedManifestPolicy(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	file := File{1234, strings.Repeat("1", 64)}
	base := func() Manifest {
		return Manifest{
			Schema: 1, Repository: Repository, Sequence: 2, Version: "2.0.1",
			SkillsVersion: "2.0.0", Protocol: version.Protocol, Commit: strings.Repeat("f", 40),
			Notes: "更新经营概览", ExpiresAt: now.Add(time.Hour), Blocked: []string{"2.0.0"},
			Bootstrap: file, Artifacts: []Artifact{{"darwin-arm64", file}},
		}
	}
	sign := func(m Manifest) Signed {
		body, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return Signed{body, base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, body))}
	}
	verify := func(s Signed) (Offer, error) { return s.Verify(pub, "darwin-arm64", now) }
	offer, err := verify(sign(base()))
	if err != nil || offer.Target.Program != file || offer.Check("2.0.0", "2.0.0", 1, file) != nil {
		t.Fatal(err)
	}
	if _, err = sign(base()).Verify(nil, "darwin-arm64", now); !errors.Is(err, ErrPin) {
		t.Fatal(err)
	}
	sha256Repo := base()
	sha256Repo.Commit = strings.Repeat("a", 64)
	if _, err = verify(sign(sha256Repo)); err != nil {
		t.Fatal(err)
	}
	raw := sign(base())
	raw.Payload[0] ^= 1
	if _, err = verify(raw); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	for name, alter := range map[string]func(*Manifest){
		"other repository":  func(m *Manifest) { m.Repository = "someone/else" },
		"short object id":   func(m *Manifest) { m.Commit = strings.Repeat("a", 48) },
		"developer build":   func(m *Manifest) { m.Version = "2.0.0-dev.9" },
		"missing bootstrap": func(m *Manifest) { m.Bootstrap = File{} },
		"repeated target":   func(m *Manifest) { m.Artifacts = append(m.Artifacts, m.Artifacts[0]) },
		"unverified arch":   func(m *Manifest) { m.Artifacts[0].Platform = "linux-arm64" },
		"mixed channels":    func(m *Manifest) { m.Artifacts = append(m.Artifacts, Artifact{"linux-amd64", file}) },
		"wrong platform":    func(m *Manifest) { m.Artifacts[0].Platform = "windows-amd64" },
		"digest":            func(m *Manifest) { m.Artifacts[0].Program.SHA256 = "x" },
		"missing program":   func(m *Manifest) { m.Artifacts[0].Program.Size = 0 },
		"oversized":         func(m *Manifest) { m.Artifacts[0].Program.Size = 1 << 35 },
		"expired":           func(m *Manifest) { m.ExpiresAt = now },
		"protocol":          func(m *Manifest) { m.Protocol = "0.1.0" },
		"sequence":          func(m *Manifest) { m.Sequence = 0 },
		"path":              func(m *Manifest) { m.Version = "../../2.0.1" },
		"disabled":          func(m *Manifest) { m.Blocked = append(m.Blocked, m.Version) },
		"empty withdrawal":  func(m *Manifest) { m.Rollback, m.Blocked = true, []string{} },
		"terminal control":  func(m *Manifest) { m.Notes = "\x1b[99m" },
	} {
		t.Run(name, func(t *testing.T) {
			m := base()
			alter(&m)
			if _, err := verify(sign(m)); err == nil {
				t.Fatal("accepted invalid manifest")
			}
		})
	}
	if offer.Check("2.0.0", "2.0.0", 2, file) == nil || offer.Check("2.0.2", "2.0.0", 1, file) == nil ||
		offer.Check("2.0.1", "2.0.0", 2, File{}) == nil || offer.Check("2.0.1", "2.0.0", 3, file) == nil {
		t.Fatal("replay or silent downgrade")
	}
	rollback := base()
	rollback.Rollback = true
	rollback.Sequence = 3
	rollback.Blocked = []string{"2.0.2"}
	offer, err = verify(sign(rollback))
	if err != nil || offer.Check("2.0.2", "2.0.0", 2, file) != nil {
		t.Fatal("approved rollback not usable", err)
	}
	if offer.Check("2.0.3", "2.0.0", 2, file) == nil {
		t.Fatal("unrelated client downgraded")
	}
	for _, targets := range [][]string{{"darwin-arm64", "darwin-amd64", "windows-amd64"}, {"linux-amd64"}} {
		m := base()
		m.Commit = strings.Repeat("b", 64)
		m.Artifacts = nil
		for i, platform := range targets {
			m.Artifacts = append(m.Artifacts, Artifact{platform, File{int64(300 + i), file.SHA256}})
		}
		signed := sign(m)
		for i, platform := range targets {
			offer, err := signed.Verify(pub, platform, now)
			if err != nil || offer.Target != m.Artifacts[i] {
				t.Fatalf("wrong signed artifact for %s: %v", platform, err)
			}
		}
		for _, platform := range []string{"windows-arm64", "linux-arm64"} {
			if _, err := signed.Verify(pub, platform, now); !errors.Is(err, ErrPlatform) {
				t.Fatalf("unexpected target %s: %v", platform, err)
			}
		}
	}
}

func TestVersionOrder(t *testing.T) {
	list := []string{"2.0.0-dev.2", "2.0.0-dev.10", "2.0.0-rc.1", "2.0.0", "2.0.1", "2.1.0", "2.10.0", "3.0.0"}
	for i, a := range list {
		for j, b := range list {
			if !version.Valid(a) || (version.Compare(a, b) < 0) != (i < j) || (version.Compare(a, b) == 0) != (i == j) {
				t.Fatal(a, b)
			}
		}
	}
}
