package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/gofrs/flock"
	"github.com/lxqy1234/laicai-cli/internal/release"
	"github.com/lxqy1234/laicai-cli/internal/version"
	"github.com/lxqy1234/laicai-cli/skills"
)

type destination struct {
	Root  string    `json:"root"`
	Files inventory `json:"files"`
}

type State struct {
	ID            string                 `json:"transaction"`
	Environment   string                 `json:"environment"`
	Version       string                 `json:"version"`
	SkillsVersion string                 `json:"skillsVersion"`
	Protocol      string                 `json:"protocol"`
	Sequence      int                    `json:"sequence"`
	Program       release.File           `json:"program"`
	Entry         release.File           `json:"launcher"`
	Hosts         map[string]destination `json:"hosts"`
}

var idPattern = regexp.MustCompile(`^[0-9a-f]{24}$`)

func (l Layout) load() (State, error) {
	s := State{Hosts: map[string]destination{}}
	if err := l.checkDir(l.Base); err != nil {
		return State{}, err
	}
	if !exists(l.record()) {
		return s, nil
	}
	if readJSON(l.record(), &s) != nil || !idPattern.MatchString(s.ID) || !version.Valid(s.Version) ||
		!version.Valid(s.SkillsVersion) || (s.Environment != "dev" && s.Environment != "online") || s.Protocol != version.Protocol ||
		s.Hosts == nil || s.Sequence < 0 || s.Sequence > 2147483647 || !s.Entry.Valid() || !s.Program.Valid() {
		return State{}, ErrState
	}
	for agent, d := range s.Hosts {
		if (agent != "workbuddy" && agent != "codex") || !filepath.IsAbs(d.Root) || len(d.Files) != 2 {
			return State{}, ErrState
		}
		for name, t := range d.Files {
			if !skills.Pilot(name) || t["SKILL.md"] == "" {
				return State{}, ErrState
			}
			for path, sum := range t {
				if !skills.ValidPath(name+"/"+path) || !release.IsDigest(sum) {
					return State{}, ErrState
				}
			}
		}
	}
	return s, nil
}

func (l Layout) lock() (func(), error) {
	if err := l.checkDir(l.Base); err != nil {
		return nil, err
	}
	if os.MkdirAll(l.Base, 0700) != nil {
		return nil, ErrIO
	}
	path := filepath.Join(l.Base, "install.lock")
	if exists(path) {
		if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() || linked(fi) {
			return nil, ErrConflict
		}
	}
	lock := flock.New(path)
	ok, err := lock.TryLock()
	if err != nil {
		return nil, ErrIO
	}
	if !ok {
		return nil, ErrBusy
	}
	return func() { _ = lock.Unlock() }, nil
}

// Entries name only managed slots. Recovery never treats an arbitrary path
// stored in a journal as a destination. Backup existence tells us whether a
// move happened even if the machine stopped between rename and the next write.
type change struct {
	Slot   string `json:"slot"`
	Name   string `json:"name"`
	Root   string `json:"root,omitempty"`
	Before tree   `json:"before"`
	After  tree   `json:"after"`
}

type journal struct {
	ID       string   `json:"id"`
	Previous string   `json:"previous"`
	Changes  []change `json:"changes"`
}

func (l Layout) target(c change) (string, error) {
	switch c.Slot {
	case "program":
		if !version.Valid(c.Name) {
			return "", ErrState
		}
		return filepath.Dir(l.program(c.Name)), nil
	case "entry":
		if c.Name != l.Name {
			return "", ErrState
		}
		return l.Entry, nil
	default:
		root, ok := l.Roots[c.Slot]
		if !ok || c.Root != root.Dir || !(skills.Pilot(c.Name) || c.Name == "Laicai-CLI" || c.Name == "laicai-bi") {
			return "", ErrState
		}
		return filepath.Join(root.Dir, c.Name), nil
	}
}

func matches(path string, t tree) bool {
	if t == nil {
		return !exists(path)
	}
	if digest, ok := t["."]; ok {
		info, err := fileInfo(path, 256<<20)
		return err == nil && info.SHA256 == digest
	}
	current, err := snapshot(path, t)
	return err == nil && equal(current, t)
}

func move(src, dst string) error {
	if exists(dst) {
		return ErrConflict
	}
	if err := os.Rename(src, dst); err != nil {
		if fileBusy(err) {
			return ErrBusy
		}
		return ErrIO
	}
	syncDir(filepath.Dir(src))
	syncDir(filepath.Dir(dst))
	return nil
}

func (l Layout) work(id string) string { return filepath.Join(l.Base, "backups", id) }
func (l Layout) stagePath(id string, i int) string {
	return filepath.Join(l.work(id), strconv.Itoa(i)+".new")
}

func (l Layout) backup(id string, c change) string {
	return filepath.Join(l.work(id), c.Slot, c.Name)
}

func (l Layout) switchOne(j journal, i int) error {
	c := j.Changes[i]
	target, err := l.target(c)
	if err != nil {
		return err
	}
	parent := filepath.Dir(target)
	if err = l.checkDir(parent); err != nil {
		return err
	}
	if os.MkdirAll(parent, 0700) != nil {
		return ErrIO
	}
	stage, backup := l.stagePath(j.ID, i), l.backup(j.ID, c)
	if !matches(target, c.Before) || !matches(stage, c.After) {
		return ErrConflict
	}
	if c.Before != nil {
		if l.checkDir(filepath.Dir(backup)) != nil || os.MkdirAll(filepath.Dir(backup), 0700) != nil {
			return ErrIO
		}
		if err = move(target, backup); err != nil {
			return err
		}
		if !matches(backup, c.Before) {
			return ErrConflict
		}
	}
	if c.After != nil {
		return move(stage, target)
	}
	return nil
}

func (l Layout) restoreOne(j journal, i int) error {
	c := j.Changes[i]
	target, err := l.target(c)
	if err != nil || l.checkDir(filepath.Dir(target)) != nil {
		return ErrState
	}
	stage, backup := l.stagePath(j.ID, i), l.backup(j.ID, c)
	if l.checkDir(filepath.Dir(backup)) != nil {
		return ErrState
	}
	if !exists(backup) && matches(target, c.Before) {
		return nil
	}
	if c.Before != nil && !matches(backup, c.Before) {
		return ErrConflict
	}
	if exists(target) {
		// Never remove a user's edits made during an interrupted switch.
		if c.After == nil || !matches(target, c.After) || exists(stage) {
			return ErrConflict
		}
		if err = move(target, stage); err != nil {
			return err
		}
	}
	if c.Before != nil {
		return move(backup, target)
	}
	return nil
}

func (l Layout) readJournal() (journal, error) {
	var j journal
	if readJSON(l.pending(), &j) != nil || !idPattern.MatchString(j.ID) ||
		j.Previous != "" && !idPattern.MatchString(j.Previous) || l.checkDir(l.work(j.ID)) != nil {
		return journal{}, ErrState
	}
	for _, c := range j.Changes {
		if _, err := l.target(c); err != nil {
			return journal{}, err
		}
	}
	return j, nil
}

func (l Layout) recover() error {
	if !exists(l.pending()) {
		return nil
	}
	j, err := l.readJournal()
	if err != nil {
		return err
	}
	return l.finishJournal(j)
}

func (l Layout) finishJournal(j journal) error {
	state, err := l.load()
	if err != nil {
		return err
	}
	if state.ID != j.ID {
		if state.ID != j.Previous {
			return ErrState
		}
		var unresolved []string
		for i := len(j.Changes) - 1; i >= 0; i-- {
			if l.restoreOne(j, i) != nil {
				c := j.Changes[i]
				unresolved = append(unresolved, c.Slot+"/"+c.Name)
			}
		}
		if len(unresolved) > 0 {
			return fmt.Errorf("%w；未恢复：%s。请保留 backups/%s", ErrInterrupted, strings.Join(unresolved, "、"), j.ID)
		}
	}
	if os.Remove(l.pending()) != nil {
		return ErrInterrupted
	}
	syncDir(l.Base)
	if state.ID != j.ID {
		// Preserve unexpected files in a recovered transaction for review.
		for i, c := range j.Changes {
			stage := l.stagePath(j.ID, i)
			if c.After != nil && matches(stage, c.After) {
				_ = os.RemoveAll(stage)
			}
		}
	}
	_ = os.Remove(l.work(j.ID)) // empty directories only
	return nil
}

func (l Layout) commit(j journal, next State) error {
	if err := saveJSON(l.pending(), j); err != nil {
		return err
	}
	var err error
	for i := range j.Changes {
		if err = l.switchOne(j, i); err != nil {
			break
		}
	}
	// A single durable record is the commit point for both launcher and hosts.
	if err == nil {
		err = saveJSON(l.record(), next)
	}
	if restoreErr := l.recover(); restoreErr != nil {
		return errors.Join(err, restoreErr)
	}
	return err
}
