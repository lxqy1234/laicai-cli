package desktop

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/zalando/go-keyring"
	"golang.org/x/sys/unix"
)

const (
	sessionArg = "--internal-session-vault"
	rpcLimit   = 32 << 10
	rpcTimeout = 2 * time.Second
)

type socketItems struct{ path string }

func sessionPrefix() string { return fmt.Sprintf("/tmp/.lc-%x-", os.Geteuid()) }

func processStore(s sessionItems) socketItems {
	return socketItems{filepath.Join(sessionPrefix()+s.prefix, "vault")}
}

func (s socketItems) backend() (vaultBackend, error) {
	if err := s.privateDir(false); err != nil && err != keyring.ErrNotFound {
		return vaultBackend{}, sessionUnavailable
	}
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return vaultBackend{}, sessionUnavailable
	}
	unix.Close(fd)
	return vaultBackend{open: func() (vaultItems, error) { return s, nil }, temporary: true, byteLimit: sessionItemLimit}, nil
}

func owned(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid())
}

func (s socketItems) privateDir(create bool) error {
	dir := filepath.Dir(s.path)
	if !strings.HasPrefix(dir, sessionPrefix()) || filepath.Dir(dir) != "/tmp" ||
		filepath.Base(s.path) != "vault" || len(s.path) > 107 {
		return sessionUnavailable
	}
	if create {
		// Do not create a predictable socket path below an untrusted /tmp.
		base, err := os.Lstat("/tmp")
		if err != nil || !base.IsDir() || (!owned(base) && base.Sys().(*syscall.Stat_t).Uid != 0) ||
			(base.Mode().Perm()&0022 != 0 && base.Mode()&os.ModeSticky == 0) {
			return sessionUnavailable
		}
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return sessionUnavailable
		}
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return keyring.ErrNotFound
	}
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || !owned(info) {
		return sessionUnavailable
	}
	return nil
}

func (s socketItems) inspect() (os.FileInfo, error) {
	if err := s.privateDir(false); err != nil {
		return nil, err
	}
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, keyring.ErrNotFound
	}
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0600 || !owned(info) {
		return nil, sessionUnavailable
	}
	return info, nil
}

// Never unlink a replacement socket or a user-created file, even after a crash.
func (s socketItems) cleanup(old os.FileInfo) {
	if info, err := s.inspect(); err == nil && os.SameFile(info, old) && os.Remove(s.path) == nil {
		_ = os.Remove(filepath.Dir(s.path))
	}
}

func sameUser(c *net.UnixConn) bool {
	fd, err := c.SyscallConn()
	var peer *unix.Ucred
	return err == nil && fd.Control(func(n uintptr) {
		peer, _ = unix.GetsockoptUcred(int(n), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}) == nil && peer != nil && peer.Uid == uint32(os.Geteuid())
}

func (s socketItems) start() error {
	isNew := s.privateDir(false) == keyring.ErrNotFound
	if err := s.privateDir(true); err != nil {
		return sessionUnavailable
	}
	handedOff := false
	defer func() {
		if isNew && !handedOff {
			_ = os.Remove(filepath.Dir(s.path))
		}
	}()
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: s.path, Net: "unix"})
	if err != nil {
		return sessionUnavailable
	}
	defer ln.Close()
	if os.Chmod(s.path, 0600) != nil {
		return sessionUnavailable
	}
	f, err := ln.File()
	if err != nil {
		return sessionUnavailable
	}
	defer f.Close()
	// Re-exec exactly this image. No credential or caller environment in the
	// child, no stdout/stderr pipes keeping its launcher alive, no TCP port.
	cmd := exec.Command("/proc/self/exe", sessionArg)
	cmd.Dir = "/"
	cmd.ExtraFiles = []*os.File{f}
	cmd.Env = []string{"GOTRACEBACK=none", "GOMAXPROCS=1", "GOMEMLIMIT=12MiB"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if cmd.Start() != nil {
		return sessionUnavailable
	}
	ln.SetUnlinkOnClose(false)
	handedOff = true
	go cmd.Wait()
	return nil
}

func (s socketItems) connect(start bool) (*net.UnixConn, error) {
	info, err := s.inspect()
	if err == nil {
		raw, e := net.DialTimeout("unix", s.path, rpcTimeout)
		if e == nil {
			c := raw.(*net.UnixConn)
			if !sameUser(c) || c.SetDeadline(time.Now().Add(rpcTimeout)) != nil {
				c.Close()
				return nil, sessionUnavailable
			}
			return c, nil
		}
		if !errors.Is(e, unix.ECONNREFUSED) && !errors.Is(e, os.ErrNotExist) {
			return nil, sessionUnavailable
		}
		s.cleanup(info)
	} else if err != keyring.ErrNotFound {
		return nil, err
	}
	if !start {
		return nil, keyring.ErrNotFound
	}
	if err := s.start(); err != nil {
		return nil, err
	}
	return s.connect(false)
}

func (s socketItems) call(r sessionRequest) ([]byte, error) {
	c, err := s.connect(r.Op == "set" || r.Op == "probe")
	if err != nil {
		return nil, err
	}
	defer c.Close()
	var response sessionReply
	if json.NewEncoder(c).Encode(r) != nil || json.NewDecoder(io.LimitReader(c, rpcLimit)).Decode(&response) != nil {
		return nil, sessionUnavailable
	}
	switch response.Code {
	case "ok":
		return response.Value, nil
	case "missing":
		return nil, keyring.ErrNotFound
	case "restart":
		return nil, sessionRestart
	default:
		return nil, sessionUnavailable
	}
}

func (s socketItems) preflight(replace bool) error {
	marker := []byte(rand.Text())
	got, err := s.call(sessionRequest{Op: "probe", Value: marker, Replace: replace})
	if err == sessionRestart {
		return err
	}
	if err != nil || !bytes.Equal(marker, got) {
		return sessionUnavailable
	}
	return nil
}

func (s socketItems) get(slot string) (string, error) {
	data, err := s.call(sessionRequest{Op: "get", Slot: slot})
	return string(data), err
}
func (s socketItems) set(slot, raw string, expiry time.Time) error {
	_, err := s.call(sessionRequest{Op: "set", Slot: slot, Value: []byte(raw), Expires: expiry})
	return err
}
func (s socketItems) remove(slot string) error {
	_, err := s.call(sessionRequest{Op: "remove", Slot: slot})
	return err
}
func (s socketItems) close() {}

// SessionHelper handles only an inherited, private Unix listener. A manually
// supplied flag, stdin, a regular file or an inherited TCP socket cannot start it.
func SessionHelper() (bool, int) {
	if len(os.Args) != 2 || os.Args[1] != sessionArg {
		return false, 0
	}
	address, err := unix.Getsockname(3)
	addr, ok := address.(*unix.SockaddrUnix)
	if err != nil || !ok {
		return true, 1
	}
	if accepting, err := unix.GetsockoptInt(3, unix.SOL_SOCKET, unix.SO_ACCEPTCONN); err != nil || accepting != 1 {
		return true, 1
	}
	s := socketItems{addr.Name}
	info, err := s.inspect()
	if err != nil {
		return true, 1
	}
	cleaned := false
	defer func() {
		if !cleaned {
			s.cleanup(info)
		}
	}()
	if unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{}) != nil ||
		unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) != nil {
		return true, 1
	}
	fd := os.NewFile(3, "listener")
	ln, err := net.FileListener(fd)
	fd.Close()
	if err != nil {
		return true, 1
	}
	defer ln.Close()
	listener, ok := ln.(*net.UnixListener)
	if !ok {
		return true, 1
	}
	listener.SetUnlinkOnClose(false)
	state := newSessionMemory(time.Now())
	defer state.clear()
	for {
		if !time.Now().Before(state.until) {
			return true, 0
		}
		if listener.SetDeadline(state.until) != nil {
			return true, 1
		}
		c, err := listener.AcceptUnix()
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				return true, 0
			}
			return true, 1
		}
		// One bounded request at a time. Never allocate a goroutine per peer.
		deadline := time.Now().Add(rpcTimeout)
		if deadline.After(state.until) {
			deadline = state.until
		}
		var req sessionRequest
		if !sameUser(c) || c.SetDeadline(deadline) != nil ||
			json.NewDecoder(io.LimitReader(c, rpcLimit)).Decode(&req) != nil {
			c.Close()
			continue
		}
		response, stop := state.handle(req, time.Now())
		if stop {
			listener.Close()
			s.cleanup(info)
			cleaned = true
		}
		_ = json.NewEncoder(c).Encode(response)
		c.Close()
		if stop {
			return true, 0
		}
	}
}
