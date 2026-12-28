package desktop

import (
	"errors"
	"time"

	"github.com/zalando/go-keyring"
)

const (
	sessionItemLimit = 16 << 10
	startupLimit     = 4 * time.Second
)

var sessionRestart = newProblem(3, "SESSION_RESTART_REQUIRED", "当前短期会话不能延长或换发。请先运行 laicai-cli auth logout，再运行 laicai-cli auth login --device-code 重新验证。")

type linuxStorage int

const (
	secretServiceStore linuxStorage = iota + 1
	kernelStore
	processMemoryStore
)

var (
	noKernel          = errors.New("kernel keyring disabled")
	sessionUnreadable = newProblem(1, "SESSION_UNREADABLE", "无法核对此终端的原有短期授权。为避免切换到旧账号，请先检查本机权限和会话状态，再重试。")
	sessionConflict   = newProblem(1, "SESSION_CONFLICT", "本机同时存在两份短期授权，未自动选择账号。请在经营 BI 核对并撤销授权，等待临时会话到期后重新验证。")
)

// Never reinterpret an unreadable worker or keyring as "empty". An explicitly
// disabled syscall differs from a failing read: it must not disable a usable
// Secret Service. Existing short grants are never copied into that service.
func selectLinuxStorage(desktop bool, workerErr error, kernelActive bool, kernelErr error) (linuxStorage, error) {
	if workerErr != nil && !errors.Is(workerErr, keyring.ErrNotFound) ||
		kernelErr != nil && !errors.Is(kernelErr, noKernel) {
		return 0, sessionUnreadable
	}
	if workerErr == nil {
		if kernelActive {
			return 0, sessionConflict
		}
		return processMemoryStore, nil
	}
	if kernelActive {
		return kernelStore, nil
	}
	if desktop {
		return secretServiceStore, nil
	}
	if errors.Is(kernelErr, noKernel) {
		return processMemoryStore, nil
	}
	return kernelStore, nil
}

// The Linux process fallback exposes exactly four in-memory items, never
// arbitrary keys. The same expiry covers staging, activation and promotion.
type sessionRequest struct {
	Op      string
	Slot    string
	Value   []byte
	Expires time.Time
	Replace bool
}

type sessionReply struct {
	Code  string
	Value []byte
}

type sessionMemory struct {
	items       map[string][]byte
	expires     time.Time // signed wall-clock deadline
	hard, until time.Time // also bounded by a monotonic clock
}

func newSessionMemory(now time.Time) sessionMemory {
	return sessionMemory{items: make(map[string][]byte), hard: now.Add(sessionTTL), until: now.Add(startupLimit)}
}

func (m *sessionMemory) clear() {
	for slot, item := range m.items {
		clear(item)
		delete(m.items, slot)
	}
}

func (m *sessionMemory) handle(r sessionRequest, now time.Time) (sessionReply, bool) {
	if !now.Before(m.until) || !m.expires.IsZero() && !now.Before(m.expires) {
		return sessionReply{Code: "missing"}, true
	}
	if r.Op == "status" {
		return sessionReply{Code: "ok"}, false
	}
	if r.Op == "probe" {
		if r.Replace && len(m.items) > 0 {
			return sessionReply{Code: "restart"}, false
		}
		return sessionReply{Code: "ok", Value: r.Value}, len(m.items) == 0
	}
	switch r.Slot {
	case pending, pending + ".gateway", current, current + ".gateway":
	default:
		return sessionReply{Code: "invalid"}, false
	}
	switch r.Op {
	case "get":
		if data, ok := m.items[r.Slot]; ok {
			return sessionReply{Code: "ok", Value: data}, false
		}
		return sessionReply{Code: "missing"}, false
	case "set":
		if len(r.Value) == 0 || len(r.Value) > sessionItemLimit || !validSessionExpiry(r.Expires, now) {
			return sessionReply{Code: "invalid"}, false
		}
		if m.expires.IsZero() {
			m.expires = r.Expires
			// Keep a monotonic stop even if the wall clock is moved backwards.
			if end := now.Add(r.Expires.Sub(now)); end.Before(m.hard) {
				m.hard = end
			}
		} else if !r.Expires.Equal(m.expires) {
			return sessionReply{Code: "restart"}, false
		}
		clear(m.items[r.Slot])
		m.items[r.Slot] = r.Value
	case "remove":
		clear(m.items[r.Slot])
		delete(m.items, r.Slot)
	default:
		return sessionReply{Code: "invalid"}, false
	}
	// A lost client cannot leave an orphaned half-write or a helper waiting
	// for its first item until the full grant deadline.
	if (m.items[pending] != nil && m.items[pending+".gateway"] != nil) ||
		(m.items[current] != nil && m.items[current+".gateway"] != nil) {
		m.until = m.hard
	} else {
		if idle := now.Add(startupLimit); idle.Before(m.until) {
			m.until = idle
		}
		if m.hard.Before(m.until) {
			m.until = m.hard
		}
	}
	return sessionReply{Code: "ok"}, len(m.items) == 0
}
