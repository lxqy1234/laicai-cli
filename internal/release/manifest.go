// Package release verifies the exact bytes signed by the release operator.
// No private key, storage URL, OAuth token or gateway key is part of a manifest.
package release

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lxqy1234/laicai-cli/bootstrap"
	"github.com/lxqy1234/laicai-cli/internal/version"
)

const Repository = "lxqy1234/laicai-cli"

var (
	ErrPin      = errors.New("此构建未绑定版本公钥，请从 GitHub Releases 获取来菜 CLI")
	ErrInvalid  = errors.New("版本签名、有效期或平台信息不正确，已停止更新")
	ErrStale    = errors.New("发布序号过旧、重复版本内容不一致或回退未经批准，已停止更新")
	ErrPlatform = errors.New("当前平台尚未通过验收，请在 GitHub Releases 查看支持范围")
)

func Platform() string { return runtime.GOOS + "-" + runtime.GOARCH }
func PublicKey() ed25519.PublicKey {
	key, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimSpace(bootstrap.ReleaseKey))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil
	}
	return key
}

// The detached signature covers the downloaded manifest.json bytes exactly.
type Signed struct {
	Payload   []byte
	Signature string
}

type File struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func IsDigest(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == 64 && err == nil && strings.ToLower(s) == s
}
func (f File) Valid() bool { return f.Size > 0 && f.Size <= 256<<20 && IsDigest(f.SHA256) }

type Artifact struct {
	Platform string `json:"platform"`
	Program  File   `json:"program"`
}

type Manifest struct {
	Schema        int        `json:"schema"`
	Repository    string     `json:"repository"`
	Sequence      int        `json:"sequence"`
	Version       string     `json:"version"`
	SkillsVersion string     `json:"skillsVersion"`
	Protocol      string     `json:"protocol"`
	Commit        string     `json:"commit"`
	Notes         string     `json:"notes"`
	ExpiresAt     time.Time  `json:"expiresAt"`
	Rollback      bool       `json:"rollback"`
	Blocked       []string   `json:"blockedVersions"`
	Bootstrap     File       `json:"bootstrap"`
	Artifacts     []Artifact `json:"artifacts"`
}

type Offer struct {
	Manifest
	Target Artifact
}

func publicVersion(v string) bool {
	return version.Valid(v) && strings.HasPrefix(v, "2.") && !strings.Contains(v, "-dev.")
}

// Verify before using any text, paths or version decisions from a release.
func (s Signed) Verify(pin ed25519.PublicKey, platform string, now time.Time) (Offer, error) {
	if len(pin) != ed25519.PublicKeySize {
		return Offer{}, ErrPin
	}
	if len(s.Payload) > 32768 || len(s.Signature) != 86 {
		return Offer{}, ErrInvalid
	}
	raw := s.Payload
	sig, err := base64.RawURLEncoding.Strict().DecodeString(s.Signature)
	if err != nil || !ed25519.Verify(pin, raw, sig) || !utf8.Valid(raw) {
		return Offer{}, ErrInvalid
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&m) != nil || dec.Decode(new(any)) != io.EOF || m.Schema != 1 ||
		m.Repository != Repository || !m.Bootstrap.Valid() ||
		!m.ExpiresAt.After(now) || m.Sequence <= 0 || m.Sequence > 2147483647 ||
		!publicVersion(m.Version) || !version.Valid(m.SkillsVersion) ||
		m.Protocol != version.Protocol || strings.TrimSpace(m.Notes) == "" || len(m.Notes) > 4096 ||
		strings.IndexFunc(m.Notes, unicode.IsControl) >= 0 || m.Blocked == nil ||
		m.Rollback && len(m.Blocked) == 0 ||
		slices.Contains(m.Blocked, m.Version) || len(m.Artifacts) == 0 || len(m.Artifacts) > 3 {
		return Offer{}, ErrInvalid
	}
	// Use the complete Git object ID for either repository format.
	if _, err := hex.DecodeString(m.Commit); err != nil || (len(m.Commit) != 40 && len(m.Commit) != 64) || strings.ToLower(m.Commit) != m.Commit {
		return Offer{}, ErrInvalid
	}
	for _, v := range m.Blocked {
		if !version.Valid(v) || !strings.HasPrefix(v, "2.") {
			return Offer{}, ErrInvalid
		}
	}
	seen := map[string]bool{}
	var target Artifact
	channel := bootstrap.ManifestName(m.Artifacts[0].Platform)
	for _, a := range m.Artifacts {
		if channel == "" || bootstrap.ManifestName(a.Platform) != channel {
			return Offer{}, ErrInvalid
		}
		if seen[a.Platform] || !a.Program.Valid() {
			return Offer{}, ErrInvalid
		}
		seen[a.Platform] = true
		if a.Platform == platform {
			target = a
		}
	}
	if target.Platform == "" {
		return Offer{}, ErrPlatform
	}
	return Offer{m, target}, nil
}

// A newer release sequence may deliberately point back to a previously
// approved immutable package. A lower version alone is never an instruction.
func (o Offer) Check(current, skills string, sequence int, program File) error {
	if !version.Valid(current) || o.Sequence < sequence {
		return ErrStale
	}
	switch {
	case o.Version == current:
		if o.SkillsVersion != skills || o.Target.Program != program {
			return ErrStale
		}
	case o.Sequence == sequence || version.Compare(o.Version, current) < 0 && (!o.Rollback || !slices.Contains(o.Blocked, current)):
		return ErrStale
	}
	return nil
}
