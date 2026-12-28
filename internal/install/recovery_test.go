package install

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lxqy1234/laicai-cli/internal/release"
	"github.com/lxqy1234/laicai-cli/internal/version"
)

func TestFailedUpdateLeavesBothClientsAndProgramUntouched(t *testing.T) {
	l := home(t)
	_, err := l.run(t.Context(), Request{Action: "install", Agents: []string{"workbuddy", "codex"}, Confirm: confirm}, nil, currentExe(t))
	must(t, err)
	before, err := l.load()
	must(t, err)
	// Offer the stable counterpart of the development build, not a fixed
	// version that becomes a downgrade as soon as the next patch starts.
	next, _, _ := strings.Cut(before.Version, "-")
	nextSkills, _, _ := strings.Cut(before.SkillsVersion, "-")
	source := &failedSource{offer: release.Offer{Manifest: release.Manifest{
		Version: next, SkillsVersion: nextSkills, Protocol: version.Protocol, Sequence: before.Sequence + 1,
		Notes: "验证更新", ExpiresAt: time.Now().Add(time.Minute)},
		Target: release.Artifact{Program: release.File{Size: 3, SHA256: strings.Repeat("1", 64)}}}}
	req := Request{Action: "update", Check: true}
	apply := func() error { _, err := l.run(t.Context(), req, source, l.program(version.CLI)); return err }
	must(t, apply())
	req.Check = false
	if err = apply(); !errors.Is(err, ErrConfirm) || source.fetches != 0 {
		t.Fatal("early download")
	}
	req.Confirm = confirm
	source.offline = true
	if err = apply(); err == nil || err.Error() != "offline" {
		t.Fatal(err)
	}
	source.offline = false
	if err = apply(); !errors.Is(err, ErrIntegrity) || source.fetches != 2 {
		t.Fatal(err)
	}
	s, err := l.load()
	must(t, err)
	if s.ID != before.ID || exists(l.pending()) || !programMatches(l.program(s.Version), s.Program) {
		t.Fatal("previous program changed")
	}
	for _, h := range s.Hosts {
		for name, tree := range h.Files {
			if !matches(filepath.Join(h.Root, name), tree) {
				t.Fatal("Skill changed")
			}
		}
	}
}

func TestInterruptedMultiHostSwitch(t *testing.T) {
	for _, phase := range []string{"written", "moved", "switched", "interfered", "committed", "write-failed"} {
		t.Run(phase, func(t *testing.T) {
			l := home(t)
			_, err := l.run(t.Context(), Request{Action: "install", Agents: []string{"workbuddy", "codex"}, Confirm: confirm}, nil, currentExe(t))
			must(t, err)
			before, err := l.load()
			must(t, err)
			j := journal{ID: strings.Repeat("1", 24), Previous: before.ID}
			b := []byte("新内容")
			digest := sha256.Sum256(b)
			for _, a := range []string{"workbuddy", "codex"} {
				const name = "laicai-shared"
				c := change{a, name, l.Roots[a].Dir, before.Hosts[a].Files[name], tree{"SKILL.md": hex.EncodeToString(digest[:])}}
				write(t, filepath.Join(l.stagePath(j.ID, len(j.Changes)), "SKILL.md"), b)
				j.Changes = append(j.Changes, c)
			}
			must(t, saveJSON(l.pending(), j))
			target, err := l.target(j.Changes[0])
			must(t, err)
			switch phase {
			case "moved":
				backup := l.backup(j.ID, j.Changes[0])
				must(t, os.MkdirAll(filepath.Dir(backup), 0700))
				must(t, move(target, backup))
			case "switched", "interfered", "committed":
				must(t, l.switchOne(j, 0))
			case "write-failed":
				must(t, os.Remove(filepath.Join(l.stagePath(j.ID, 1), "SKILL.md")))
				if err := l.commit(j, before); err == nil {
					t.Fatal("second host failure ignored")
				}
			}
			if phase == "interfered" {
				p := filepath.Join(target, "SKILL.md")
				write(t, p, []byte("用户新改动"))
				err = l.recover()
				if !errors.Is(err, ErrInterrupted) || !strings.Contains(err.Error(), "workbuddy/laicai-shared") || !exists(l.pending()) {
					t.Fatal(err)
				}
				got, _ := os.ReadFile(p)
				if string(got) != "用户新改动" {
					t.Fatal("overwrote conflict")
				}
				write(t, p, b)
			}
			if phase == "committed" {
				must(t, l.switchOne(j, 1))
				before.ID = j.ID
				for _, c := range j.Changes {
					before.Hosts[c.Slot].Files[c.Name] = c.After
				}
				must(t, saveJSON(l.record(), before))
			}
			must(t, l.recover())
			must(t, l.recover())
			if exists(l.pending()) {
				t.Fatal("recovery not idempotent")
			}
			for _, c := range j.Changes {
				want := c.Before
				if phase == "committed" {
					want = c.After
				}
				dest, err := l.target(c)
				must(t, err)
				if !matches(dest, want) {
					t.Fatalf("%s failed recovery", c.Slot)
				}
			}
		})
	}
}

func TestFirstInstallRecoveryIsExplicitAndDoesNotReinstall(t *testing.T) {
	l := home(t)
	j := journal{ID: strings.Repeat("2", 24)}
	entry := []byte("incomplete launcher")
	digest := sha256.Sum256(entry)
	j.Changes = []change{{Slot: "entry", Name: l.Name, After: tree{".": hex.EncodeToString(digest[:])}}}
	write(t, l.stagePath(j.ID, 0), entry)
	must(t, saveJSON(l.pending(), j))
	must(t, l.switchOne(j, 0))
	request := Request{Action: "install", Preview: true}
	run := func() (Plan, error) { return l.run(t.Context(), request, nil, currentExe(t)) }
	p, err := run()
	must(t, err)
	if p.Status != "recovery" || !exists(l.Entry) || !exists(l.pending()) {
		t.Fatal("preview changed the unfinished transaction")
	}
	request.Preview, request.Confirm = false, confirm
	if _, err = run(); !errors.Is(err, ErrInterrupted) || !exists(l.pending()) {
		t.Fatal("ordinary install silently recovered a previous transaction")
	}
	request.Recover = true
	request.Confirm = nil
	if _, err = run(); !errors.Is(err, ErrConfirm) || !exists(l.pending()) {
		t.Fatal("recovery skipped confirmation")
	}
	request.Confirm = confirm
	p, err = run()
	must(t, err)
	if p.Status != "recovered" || exists(l.Entry) || exists(l.pending()) || exists(l.record()) {
		t.Fatal("did not recover the initial empty installation")
	}
	if _, err = run(); !errors.Is(err, ErrNoRecovery) || exists(l.record()) || exists(l.Entry) {
		t.Fatal("repeating a recovery triggered an install")
	}
}

func TestRecoveryConfirmationDoesNotTransferToAnotherTransaction(t *testing.T) {
	l := home(t)
	must(t, os.MkdirAll(l.Base, 0700))
	must(t, saveJSON(l.pending(), journal{ID: strings.Repeat("1", 24)}))
	replacement := journal{ID: strings.Repeat("2", 24)}
	req := Request{Action: "install", Recover: true, Confirm: func(Plan) bool {
		// A second process finished the original recovery and started a new
		// transaction while the first process was waiting for confirmation.
		must(t, saveJSON(l.pending(), replacement))
		return true
	}}
	_, err := l.run(t.Context(), req, nil, currentExe(t))
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("replacement transaction was not protected: %v", err)
	}
	pending, err := l.readJournal()
	must(t, err)
	if pending.ID != replacement.ID || exists(l.record()) {
		t.Fatal("the original confirmation changed a different transaction")
	}
}
