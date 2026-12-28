package install

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lxqy1234/laicai-cli/bootstrap"
	"github.com/lxqy1234/laicai-cli/internal/release"
	"github.com/lxqy1234/laicai-cli/internal/version"
)

// Only the transport is local. Use actual signed metadata, native binaries,
// package inspection, launch records and recovery logic under a temporary HOME.
type localRelease struct {
	release.Signed
	path string
}

func (s localRelease) Check(context.Context) (release.Offer, error) {
	return s.Verify(release.PublicKey(), release.Platform(), time.Now())
}

func (s localRelease) Download(_ context.Context, _ release.Offer, dst *os.File) error {
	f, err := os.Open(s.path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(dst, f)
	return err
}

func TestSignedUpgradeAndRollbackWhileInUse(t *testing.T) {
	if bootstrap.ManifestName(release.Platform()) == "" {
		t.Skip("no release channel for this architecture")
	}
	pin, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	pair, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	originalKey, originalCLI := bootstrap.ReleaseKey, version.CLI
	t.Cleanup(func() { bootstrap.ReleaseKey, version.CLI = originalKey, originalCLI })
	bootstrap.ReleaseKey = base64.RawURLEncoding.EncodeToString(pin)
	bundle, err := LocalBundle()
	must(t, err)
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	build := func(v string, seq int) string {
		t.Helper()
		const module = "github.com/lxqy1234/laicai-cli/"
		out := filepath.Join(t.TempDir(), "测试 包.exe")
		flags := fmt.Sprintf("-X %sbootstrap.ReleaseKey=%s -X %sinternal/desktop.signerPublic=%s "+
			"-X %sinternal/version.CLI=%s -X %sinternal/version.Skills=%s -X %sinternal/version.Sequence=%d",
			module, bootstrap.ReleaseKey, module, base64.RawURLEncoding.EncodeToString(pair), module, v, module, v, module, seq)
		args := []string{"build", "-mod=readonly", "-buildvcs=false", "-trimpath", "-ldflags", flags, "-o", out}
		if bundle.Environment == "dev" {
			args = append(args, "-tags=laicai_dev")
		}
		cmd := exec.CommandContext(t.Context(), "go", append(args, "../../cmd/laicai-cli")...)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build native fixture: %v\n%s", err, output)
		}
		return out
	}
	const before, after = "2.0.0", "2.1.0"
	old, next, different := build(before, 2), build(after, 3), build(before, 1)
	l := home(t)
	run := func(path string, args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), path, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run(old, "install", "--agent", "codex", "--yes")
	for _, path := range []string{l.Entry, l.program(before)} {
		f, err := os.Open(path)
		must(t, err)
		defer f.Close()
	}
	source := func(path, v string, seq int, rollback bool, blocked ...string) localRelease {
		t.Helper()
		file, err := fileInfo(path, 256<<20)
		must(t, err)
		m := release.Manifest{Schema: 1, Repository: release.Repository, Version: v, SkillsVersion: v,
			Sequence: seq, Protocol: version.Protocol, Commit: strings.Repeat("a", 64), Notes: "离线候选测试",
			ExpiresAt: time.Now().Add(time.Hour), Rollback: rollback, Blocked: append([]string{}, blocked...),
			Bootstrap: file, Artifacts: []release.Artifact{{Platform: release.Platform(), Program: file}}}
		raw, err := json.Marshal(m)
		must(t, err)
		signature := base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, raw))
		return localRelease{release.Signed{Payload: raw, Signature: signature}, path}
	}
	update := func(src localRelease, check bool) (Plan, error) {
		return l.run(t.Context(), Request{Action: "update", Check: check, Confirm: confirm}, src, l.program(version.CLI))
	}
	assertActive := func(v string, seq int) {
		t.Helper()
		s, err := l.load()
		must(t, err)
		if s.Version != v || s.SkillsVersion != v || s.Sequence != seq || len(s.Hosts["codex"].Files) != 2 ||
			run(l.Entry, "--version") != "laicai-cli "+v ||
			!programMatches(l.program(v), s.Program) || exists(l.pending()) {
			t.Fatal("active version, files and commit record disagree")
		}
		for name, tree := range s.Hosts["codex"].Files {
			if !matches(filepath.Join(l.Roots["codex"].Dir, name), tree) {
				t.Fatal("installed Skill and inventory disagree")
			}
		}
		version.CLI = v // the next invocation runs the newly selected version
	}
	assertActive(before, 2)
	upgrade := source(next, after, 3, false)
	p, err := update(upgrade, true)
	must(t, err)
	if p.Status != "available" || exists(l.program(after)) {
		t.Fatal("check downloaded or selected an update")
	}
	if _, err = update(source(next, after, 4, false), false); !errors.Is(err, ErrPackage) {
		t.Fatal("ordinary upgrade accepted a lower embedded sequence", err)
	}
	assertActive(before, 2)
	_, err = update(upgrade, false)
	must(t, err)
	assertActive(after, 3)
	for _, rejected := range []localRelease{
		source(old, before, 2, true, after), source(old, before, 4, false), source(old, before, 4, true, "2.0.1"),
	} {
		if _, err = update(rejected, false); !errors.Is(err, release.ErrStale) {
			t.Fatal("unapproved downgrade accepted", err)
		}
		assertActive(after, 3)
	}
	_, err = update(source(next, after, 4, false), false)
	must(t, err)
	assertActive(after, 4)
	// The original exact package can still register an additional agent,
	// but its older embedded sequence must never replace the policy watermark.
	run(next, "install", "--agent", "workbuddy", "--yes")
	assertActive(after, 4)
	if !exists(filepath.Join(l.Roots["workbuddy"].Dir, "laicai-shared", "SKILL.md")) {
		t.Fatal("same-version policy change blocked an additional agent")
	}
	p, err = update(source(old, before, 5, true, after), false)
	must(t, err)
	if !p.Blocked || !p.Rollback {
		t.Fatal("rollback was not disclosed")
	}
	assertActive(before, 5)
	must(t, os.Remove(filepath.Join(l.Roots["codex"].Dir, "laicai-shared", "SKILL.md")))
	run(old, "install", "--yes")
	assertActive(before, 5)
	for _, path := range []string{different, next} {
		out, err := exec.CommandContext(t.Context(), path, "install", "--dry-run").CombinedOutput()
		if err == nil || !strings.Contains(string(out), `"code":"INVALID_RELEASE"`) {
			t.Fatal("preflight trusted a same-version replacement or a stale cross-version installer")
		}
		assertActive(before, 5)
	}
	if _, err = update(upgrade, false); !errors.Is(err, release.ErrStale) {
		t.Fatal("revoked release replayed after rollback", err)
	}
	assertActive(before, 5)
}
