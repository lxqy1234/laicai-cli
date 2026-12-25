// Package install owns the per-user program, launch record and managed Skills.
// It never opens the system credential store or the 1.x credential directory.
package install

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/lxqy1234/laicai-cli/internal/demo"
	"github.com/lxqy1234/laicai-cli/internal/desktop"
	"github.com/lxqy1234/laicai-cli/internal/release"
	"github.com/lxqy1234/laicai-cli/internal/version"
	"github.com/lxqy1234/laicai-cli/skills"
)

// A trusted candidate describes its own embedded files. The old updater must
// not reinstall its old copy of the Skills when switching the executable.
const InspectArg = "__laicai_package_v1"

type Bundle struct {
	Version       string            `json:"version"`
	SkillsVersion string            `json:"skillsVersion"`
	Protocol      string            `json:"protocol"`
	Platform      string            `json:"platform"`
	Environment   string            `json:"environment"`
	Sequence      int               `json:"sequence"`
	ReleaseKey    string            `json:"releaseKey"`
	CanLogin      bool              `json:"canLogin"`
	Documents     map[string][]byte `json:"documents"`
}

var (
	ErrPackage   = errors.New("程序自检、内置 Skill 或发布信息不匹配，未启用安装包")
	ErrIntegrity = errors.New("安装包大小或摘要不符，未运行该文件")
)

func LocalBundle() (Bundle, error) {
	list, err := skills.List()
	if err != nil || len(list) != 6 {
		return Bundle{}, ErrPackage
	}
	if _, err = demo.Load(); err != nil {
		return Bundle{}, ErrPackage
	}
	seq, err := strconv.Atoi(version.Sequence)
	if err != nil || seq < 0 || seq > 2147483647 || !version.Valid(version.CLI) || !version.Valid(version.Skills) {
		return Bundle{}, ErrPackage
	}
	docs, err := skills.Documents()
	if err != nil {
		return Bundle{}, ErrPackage
	}
	key := base64.RawURLEncoding.EncodeToString(release.PublicKey())
	b := Bundle{version.CLI, version.Skills, version.Protocol, release.Platform(), desktop.Environment(),
		seq, key, desktop.New().Configured(), make(map[string][]byte)}
	for name, body := range docs {
		domain, _, _ := strings.Cut(name, "/")
		if skills.Pilot(domain) {
			b.Documents[name] = body
		}
	}
	if !b.valid() {
		return Bundle{}, ErrPackage
	}
	return b, nil
}

func (b Bundle) valid() bool {
	if b.Environment != desktop.Environment() || b.Platform != release.Platform() || b.Protocol != version.Protocol ||
		!version.Valid(b.Version) || !version.Valid(b.SkillsVersion) || b.Sequence < 0 ||
		b.ReleaseKey != base64.RawURLEncoding.EncodeToString(release.PublicKey()) ||
		(b.Sequence > 0 && (!b.CanLogin || b.ReleaseKey == "")) {
		return false
	}
	for path, data := range b.Documents {
		domain, _, _ := strings.Cut(path, "/")
		if !skills.Pilot(domain) || !skills.ValidDocument(path, data) {
			return false
		}
	}
	return b.Documents["laicai-shared/SKILL.md"] != nil && b.Documents["laicai-operations/SKILL.md"] != nil
}

func inspect(ctx context.Context, path string) (Bundle, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, InspectArg)
	var out bytes.Buffer
	cmd.Stdout = &out
	var b Bundle
	if cmd.Run() != nil || json.Unmarshal(out.Bytes(), &b) != nil || !b.valid() {
		return Bundle{}, ErrPackage
	}
	return b, nil
}
