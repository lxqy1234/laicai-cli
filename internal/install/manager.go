package install

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/lxqy1234/laicai-cli/internal/host"
	"github.com/lxqy1234/laicai-cli/internal/release"
	"github.com/lxqy1234/laicai-cli/internal/version"
)

type Source interface {
	Check(context.Context) (release.Offer, error)
	Download(context.Context, release.Offer, *os.File) error
}

type Request struct {
	Action                  string
	Agents                  []string
	Check, Preview, Migrate bool
	Recover                 bool
	Confirm                 func(Plan) bool
}

type Plan struct {
	OK            bool     `json:"ok"`
	Status        string   `json:"status"`
	Previous      string   `json:"previous,omitempty"`
	Version       string   `json:"version"`
	SkillsVersion string   `json:"skillsVersion"`
	Sequence      int      `json:"sequence"`
	Entry         string   `json:"entry"`
	Hosts         []string `json:"hosts"`
	Roots         []string `json:"roots"`
	Legacy        []string `json:"legacy,omitempty"`
	Backup        string   `json:"backup,omitempty"`
	Notes         string   `json:"notes,omitempty"`
	Size          int64    `json:"size,omitempty"`
	Rollback      bool     `json:"rollback"`
	Blocked       bool     `json:"blocked"`
	PathStatus    string   `json:"pathStatus,omitempty"`
	SkillsStatus  string   `json:"skillsStatus,omitempty"`
	AuthStatus    string   `json:"authStatus,omitempty"`
}

var (
	ErrMigration = errors.New("检测到旧版 Skill。确认备份并移出扫描目录后，请加 --migrate 再执行安装；不会导入旧凭据")
	ErrConfirm   = errors.New("未确认安装或更新，没有切换版本。请在交互终端确认，或核对预览并获准后加 --yes")
)

func samePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	x, err1 := filepath.EvalSymlinks(a)
	y, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && x == y
}

// Dispatch only when invoked at the stable entry. A candidate can therefore
// be executed and checked independently of whichever version is current.
func Dispatch() (bool, int, error) {
	l, err := Locations()
	exe, e := os.Executable()
	if err != nil || e != nil || !samePath(exe, l.Entry) {
		return false, 0, nil
	}
	s, err := l.load()
	if err != nil {
		return true, 1, err
	}
	if s.ID == "" {
		if exists(l.pending()) {
			return true, 1, ErrInterrupted
		}
		// A user may have put a standalone binary here manually. Never
		// overwrite it or mistake it for a launcher registered by us.
		return false, 0, nil
	}
	target := l.program(s.Version)
	if l.checkDir(filepath.Dir(target)) != nil || !programMatches(target, s.Program) {
		return true, 1, ErrState
	}
	code, err := dispatch(target)
	if err != nil {
		return true, 1, ErrIO
	}
	return true, code, nil
}

func programMatches(path string, want release.File) bool {
	f, err := fileInfo(path, 256<<20)
	return err == nil && f == want
}

func ActiveEntry() string {
	l, err := Locations()
	if err != nil {
		return ""
	}
	s, err := l.load()
	exe, e := os.Executable()
	if err != nil || e != nil || s.ID == "" || !samePath(exe, l.program(s.Version)) {
		return ""
	}
	return l.Entry
}

func (l Layout) checkRoots(agents []string, s State) error {
	var dirs []string
	for _, a := range agents {
		r, ok := l.Roots[a]
		if !ok || l.checkDir(r.Dir) != nil || within(l.Base, r.Dir) || within(r.Dir, l.Base) {
			return ErrState
		}
		if prev, ok := s.Hosts[a]; ok && prev.Root != r.Dir {
			return fmt.Errorf("%w：%s 的宿主目录已经改变", ErrState, a)
		}
		for _, other := range dirs {
			if strings.EqualFold(r.Dir, other) || within(r.Dir, other) || within(other, r.Dir) {
				return ErrConflict
			}
		}
		dirs = append(dirs, r.Dir)
		// Codex can also discover the generic root. Never add a second
		// copy or silently move a cross-client installation from there.
		if a == "codex" {
			generic := filepath.Join(l.Home, ".agents", "skills")
			for _, name := range []string{"laicai-shared", "laicai-operations", "laicai-bi", "Laicai-CLI"} {
				if !samePath(r.Dir, generic) && exists(filepath.Join(generic, name)) {
					return fmt.Errorf("%w：~/.agents/skills/%s", ErrConflict, name)
				}
			}
		}
	}
	return nil
}

func agentsFor(req Request, s State) []string {
	agents := slices.Clone(req.Agents)
	for a := range s.Hosts {
		agents = append(agents, a)
	}
	sort.Strings(agents)
	return slices.Compact(agents)
}

func (l Layout) hostChanges(s State, agents []string, next inventory) ([]change, []string, error) {
	if err := l.checkRoots(agents, s); err != nil {
		return nil, nil, err
	}
	var changes []change
	var legacyNames []string
	for _, a := range agents {
		root := l.Roots[a].Dir
		for _, name := range []string{"laicai-bi", "Laicai-CLI"} {
			before, v, err := legacy(filepath.Join(root, name))
			if err != nil {
				return nil, nil, fmt.Errorf("%s：%w", a, err)
			}
			if before != nil {
				changes = append(changes, change{a, name, root, before, nil})
				legacyNames = append(legacyNames, a+"/"+name+" "+v)
			}
		}
		for _, name := range []string{"laicai-shared", "laicai-operations"} {
			before, err := snapshot(filepath.Join(root, name), s.Hosts[a].Files[name])
			if err != nil {
				return nil, nil, fmt.Errorf("%s/%s：%w", a, name, err)
			}
			if !equal(before, next[name]) {
				changes = append(changes, change{a, name, root, before, next[name]})
			}
		}
	}
	return changes, legacyNames, nil
}

func (l Layout) plan(ctx context.Context, req Request, source Source, s State, exe string) (Plan, *release.Offer, error) {
	b, err := LocalBundle()
	if err != nil {
		return Plan{}, nil, err
	}
	p := Plan{OK: true, Status: "preview", Previous: s.Version, Version: b.Version, SkillsVersion: b.SkillsVersion,
		Sequence: b.Sequence, Entry: l.Entry, Hosts: agentsFor(req, s), Roots: []string{}}
	// A signed first pilot may replace an offline developer installation.
	// Never switch an installed production copy to a development endpoint.
	if s.ID != "" && s.Environment != b.Environment && !(req.Action == "install" && b.Environment == "online" && b.Sequence > 0 && s.Sequence == 0) {
		return p, nil, ErrState
	}
	if req.Action != "install" && (s.ID == "" || !samePath(exe, l.program(s.Version)) || s.Version != b.Version) {
		return p, nil, ErrUnmanaged
	}
	if req.Action == "skills repair" && len(p.Hosts) == 0 {
		return p, nil, ErrUnmanaged
	}
	if req.Action == "update" {
		offer, err := source.Check(ctx)
		if err != nil {
			return p, nil, err
		}
		if err = offer.Check(s.Version, s.SkillsVersion, s.Sequence, s.Program); err != nil {
			return p, nil, err
		}
		p.Version, p.SkillsVersion, p.Sequence = offer.Version, offer.SkillsVersion, offer.Sequence
		p.Size, p.Notes = offer.Target.Program.Size, offer.Notes
		p.Rollback = version.Compare(offer.Version, s.Version) < 0
		p.Blocked = slices.Contains(offer.Blocked, s.Version)
		p.Status = "available"
		if p.Version == s.Version && p.Sequence == s.Sequence {
			p.Status = "current"
		}
		for _, a := range p.Hosts {
			p.Roots = append(p.Roots, l.Roots[a].Dir)
		}
		if req.Check || p.Status == "current" {
			return p, &offer, nil
		}
		_, p.Legacy, err = l.hostChanges(s, p.Hosts, b.inventory())
		if err != nil {
			return p, nil, err
		}
		if len(p.Legacy) != 0 {
			return p, nil, ErrMigration
		}
		return p, &offer, nil
	}
	if req.Action == "install" && s.ID != "" && (version.Compare(b.Version, s.Version) < 0 ||
		b.Version != s.Version && b.Sequence <= s.Sequence && !(b.Environment == "dev" && s.Sequence == 0)) {
		return p, nil, release.ErrStale
	}
	if s.Version == p.Version {
		p.Sequence = max(s.Sequence, p.Sequence)
	}
	if l.checkDir(l.Bin) != nil {
		return p, nil, ErrConflict
	}
	if exists(l.Entry) && (s.ID == "" || !programMatches(l.Entry, s.Entry)) {
		return p, nil, fmt.Errorf("%w：%s", ErrConflict, l.Entry)
	}
	if s.ID != "" && s.Version == b.Version && !programMatches(exe, s.Program) {
		return p, nil, release.ErrStale
	}
	_, p.Legacy, err = l.hostChanges(s, p.Hosts, b.inventory())
	if err != nil {
		return p, nil, err
	}
	for _, a := range p.Hosts {
		p.Roots = append(p.Roots, l.Roots[a].Dir)
	}
	return p, nil, nil
}

// Run never creates a user directory, acquires a write lock, asks for a link
// or launches a new program during a read-only preview or update --check.
func Run(ctx context.Context, req Request, source Source) (Plan, error) {
	l, err := Locations()
	if err != nil {
		return Plan{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return Plan{}, ErrIO
	}
	return l.run(ctx, req, source, exe)
}

func (l Layout) run(ctx context.Context, req Request, source Source, exe string) (Plan, error) {
	s, err := l.load()
	if err != nil {
		return Plan{}, err
	}
	if req.Recover && (req.Action != "install" || req.Check || req.Preview || req.Migrate || len(req.Agents) != 0) {
		return Plan{}, ErrState
	}
	if exists(l.pending()) {
		p := Plan{OK: true, Status: "recovery", Entry: l.Entry, Version: s.Version}
		if req.Action == "install" && req.Preview {
			return p, nil
		}
		if req.Preview || req.Check || (req.Action != "skills repair" && !req.Recover) {
			return Plan{}, ErrInterrupted
		}
		j, err := l.readJournal()
		if err != nil {
			return p, err
		}
		if req.Confirm == nil || !req.Confirm(p) {
			return p, ErrConfirm
		}
		unlock, err := l.lock()
		if err != nil {
			return p, err
		}
		defer unlock()
		if !exists(l.pending()) {
			return p, ErrNoRecovery
		}
		current, err := l.readJournal()
		if err != nil || current.ID != j.ID {
			return p, ErrBusy
		}
		if err = l.finishJournal(current); err != nil {
			return p, err
		}
		p.Status = "recovered"
		return p, nil
	}
	// A concurrent repair may have completed after the user previewed it.
	// Never treat permission to recover as permission for a fresh install.
	if req.Recover {
		return Plan{}, ErrNoRecovery
	}
	p, offer, err := l.plan(ctx, req, source, s, exe)
	if err != nil || req.Preview || req.Check || p.Status == "current" {
		return p, err
	}
	if len(p.Legacy) > 0 && !req.Migrate {
		return p, ErrMigration
	}
	if req.Confirm == nil || !req.Confirm(p) {
		return p, ErrConfirm
	}
	unlock, err := l.lock()
	if err != nil {
		return p, err
	}
	defer unlock()
	check, err := l.load()
	if err != nil || check.ID != s.ID || exists(l.pending()) {
		return p, ErrBusy
	}
	var id [12]byte
	if _, err = rand.Read(id[:]); err != nil {
		return p, ErrIO
	}
	j := journal{ID: hex.EncodeToString(id[:]), Previous: s.ID}
	work := l.work(j.ID)
	if l.checkDir(work) != nil || os.MkdirAll(filepath.Dir(work), 0700) != nil || os.Mkdir(work, 0700) != nil {
		return p, ErrIO
	}
	defer func() {
		if !exists(l.pending()) && len(j.Changes) == 0 {
			_ = os.RemoveAll(work)
		}
	}()
	b, file, err := l.prepare(ctx, work, exe, source, offer, s, p)
	if err != nil {
		return p, err
	}
	changes, old, err := l.hostChanges(s, p.Hosts, b.inventory())
	if err != nil {
		return p, err
	}
	if !slices.Equal(old, p.Legacy) {
		return p, ErrConflict
	}
	for _, c := range changes {
		if c.Before[lockName] == "" {
			continue
		}
		lock := flock.New(filepath.Join(c.Root, c.Name, lockName), flock.SetFlag(os.O_RDWR))
		if ok, e := lock.TryLock(); e != nil || !ok {
			return p, ErrBusy
		}
		if runtime.GOOS == "windows" {
			// An open child prevents moving the whole legacy directory on
			// Windows. Release our probe; any new holder blocks the rename.
			// switchOne also checks contents before and after the move.
			if lock.Unlock() != nil {
				return p, ErrBusy
			}
		} else {
			defer lock.Unlock()
		}
	}
	next := State{j.ID, b.Environment, b.Version, b.SkillsVersion, b.Protocol, p.Sequence, file, s.Entry, map[string]destination{}}
	changes, err = l.stage(j.ID, b, changes, &next, p.Hosts)
	if err != nil {
		return p, err
	}
	if offer != nil && !offer.ExpiresAt.After(time.Now()) {
		return p, release.ErrInvalid
	}
	if ctx.Err() != nil {
		return p, ErrConfirm
	}
	j.Changes = changes
	if err = l.commit(j, next); err != nil {
		return p, err
	}
	if len(p.Legacy) > 0 {
		p.Backup = work
	}
	p.Status = "installed"
	p.PathStatus = host.PathStatus(l.Entry)
	p.SkillsStatus = "not_selected"
	if len(p.Hosts) > 0 {
		p.SkillsStatus = "pending_new_session"
	}
	p.AuthStatus = "not_checked"
	return p, nil
}

// Make a side-by-side copy, verify it, then run its offline package probe.
// Never run or even chmod a downloaded executable before its digest matches.
func (l Layout) prepare(ctx context.Context, work, exe string, source Source, offer *release.Offer, s State, p Plan) (Bundle, release.File, error) {
	var empty Bundle
	var zero release.File
	path := filepath.Join(work, l.Name)
	download := offer != nil && p.Version != s.Version
	if download {
		out, err := os.OpenFile(path, os.O_EXCL|os.O_WRONLY|os.O_CREATE, 0600)
		if err != nil {
			return empty, zero, ErrIO
		}
		err = source.Download(ctx, *offer, out)
		if err == nil && out.Sync() != nil {
			err = ErrIO
		}
		if out.Close() != nil && err == nil {
			err = ErrIO
		}
		if err != nil {
			return empty, zero, err
		}
	} else {
		if err := copyProgram(exe, path, 0600); err != nil {
			return empty, zero, err
		}
	}
	file, err := fileInfo(path, 256<<20)
	if err != nil || !file.Valid() || (offer != nil && file != offer.Target.Program) ||
		p.Version == s.Version && file != s.Program {
		return empty, zero, ErrIntegrity
	}
	if os.Chmod(path, 0700) != nil {
		return empty, zero, ErrIO
	}
	b, err := inspect(ctx, path)
	// Normal upgrades must carry the exact signed sequence, just like npx.
	// A higher-sequence withdrawal can re-use a previously signed binary.
	// Same-version policy changes do not download a different binary.
	if err != nil || b.Version != p.Version || b.SkillsVersion != p.SkillsVersion || b.Sequence > p.Sequence ||
		download && (b.Sequence == 0 || !offer.Rollback && b.Sequence != p.Sequence) {
		return empty, zero, ErrPackage
	}
	return b, file, nil
}

func (l Layout) stage(id string, b Bundle, changes []change, next *State, agents []string) ([]change, error) {
	source := filepath.Join(l.work(id), l.Name)
	files := b.inventory()
	for _, a := range agents {
		next.Hosts[a] = destination{l.Roots[a].Dir, files}
	}
	for i, c := range changes {
		if c.After == nil {
			continue
		}
		stage := l.stagePath(id, i)
		for rel := range c.After {
			body := b.Documents[c.Name+"/"+rel]
			path := filepath.Join(stage, filepath.FromSlash(rel))
			if os.MkdirAll(filepath.Dir(path), 0700) != nil || writeFile(path, bytes.NewReader(body), 0600) != nil {
				return nil, ErrIO
			}
			syncDir(filepath.Dir(path))
		}
	}
	dir := filepath.Dir(l.program(b.Version))
	if l.checkDir(dir) != nil || l.checkDir(l.Bin) != nil {
		return nil, ErrConflict
	}
	if exists(l.Entry) {
		if !programMatches(l.Entry, next.Entry) {
			return nil, ErrConflict
		}
	} else {
		stage := l.stagePath(id, len(changes))
		if err := copyProgram(source, stage, 0700); err != nil {
			return nil, err
		}
		next.Entry = next.Program
		changes = append(changes, change{Slot: "entry", Name: l.Name, After: tree{".": next.Entry.SHA256}})
	}
	if exists(dir) {
		if !programMatches(l.program(b.Version), next.Program) {
			return nil, ErrConflict
		}
		if os.Remove(source) != nil {
			return nil, ErrIO
		}
	} else {
		stage := l.stagePath(id, len(changes))
		if os.Mkdir(stage, 0700) != nil || move(source, filepath.Join(stage, l.Name)) != nil {
			return nil, ErrIO
		}
		changes = append(changes, change{Slot: "program", Name: b.Version, After: tree{l.Name: next.Program.SHA256}})
	}
	return changes, nil
}
