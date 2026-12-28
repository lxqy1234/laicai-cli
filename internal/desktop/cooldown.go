package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/gofrs/flock"
)

// WorkBuddy can invoke a new process for every turn. This advisory, device-local
// pause survives those invocations. It contains no identity, request or data.
type readPause struct {
	Code   string `json:"code"`
	Status int    `json:"httpStatus"`
	Until  int64  `json:"untilMs"`
	Manual bool   `json:"manual,omitempty"`
}

func cachePath(name string) string {
	cache, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(cache, "laicai-cli", environment+"."+name)
}

func pausePath() string { return cachePath("read-pause") }

// Diagnostic branch only. The worker records bounded stage timings in memory.
var pauseEvent = func(string, time.Time, error) {}

func releaseTimed(lock *flock.Flock, mode string, started time.Time) {
	end := time.Now()
	err := lock.Unlock()
	pauseEvent(mode+"unlock", end, err)
	pauseEvent(mode+"hold", started, err)
}

// A reader must not mistake an in-progress replacement for an empty cache.
// Use the same persistent lock for both sides; never hold it across HTTP.
func lockPause(path string, exclusive bool) *flock.Flock {
	started := time.Now()
	mode := "r"
	if exclusive {
		mode = "w"
	}
	name := path + ".lock"
	if path == "" || !regularOrAbsent(name) {
		pauseEvent(mode+"stat", started, os.ErrInvalid)
		return nil
	}
	pauseEvent(mode+"stat", started, nil)
	lock := flock.New(name)
	try := lock.TryRLockContext
	if exclusive {
		try = lock.TryLockContext
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	started = time.Now()
	if ok, err := try(ctx, 5*time.Millisecond); err != nil || !ok {
		if err == nil {
			err = context.DeadlineExceeded
		}
		pauseEvent(mode+"lock", started, err)
		return nil
	}
	pauseEvent(mode+"lock", started, nil)
	return lock
}

func (p readPause) reason() string {
	switch {
	case p.Code == "RATE_LIMITED" && p.Status == 429:
		return "请求频率超限"
	case p.Code == "BI_QUERY_BUSY" && p.Status == 503:
		return "经营查询队列繁忙"
	case p.Code == "PAYMENT_REQUIRED" && p.Status == 402 && p.Manual:
		return "服务返回 HTTP 402，请核对网关、套餐或额度"
	case p.Code == "AI_SHARE_CIRCUIT_OPEN" && p.Status == 503 && p.Manual:
		return "经营 BI 已暂停外部查询"
	case (p.Code == "AI_SHARE_CONFIG_MISSING" || p.Code == "CLI_PAIR_UNAVAILABLE") && p.Status == 503 && p.Manual:
		return "服务尚未完成配置"
	case p.Code == "BI_UNAVAILABLE" && (p.Status == 408 || p.Status == 502 || p.Status == 503 || p.Status == 504):
		return fmt.Sprintf("服务暂不可用（HTTP %d）", p.Status)
	}
	return ""
}

func loadPause(path string, now time.Time) readPause {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 512 {
		return readPause{}
	}
	f, err := os.Open(path)
	if err != nil {
		return readPause{}
	}
	defer f.Close()
	var p readPause
	raw, err := io.ReadAll(io.LimitReader(f, 513))
	if err != nil || len(raw) > 512 || json.Unmarshal(raw, &p) != nil || p.reason() == "" ||
		p.Until <= now.UnixMilli() || p.Until > now.Add(maxPauseSeconds*time.Second).UnixMilli() {
		return readPause{}
	}
	return p
}

func pausedRead(clock func() time.Time) *Problem {
	path := pausePath()
	if path == "" {
		return gateUnavailable
	}
	// Before the first pause there is no writer or record. Keep normal
	// reads free of lock creation, including on a fresh user profile.
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		if _, err := os.Lstat(path + ".lock"); os.IsNotExist(err) {
			return nil
		}
	}
	lock := lockPause(path, false)
	if lock == nil {
		return localFailure(1, "READ_GATE_UNAVAILABLE", "无法核对本机暂停状态，已停止后续请求。请稍后再试，或检查缓存目录权限。", "check_local", 0)
	}
	// A peer can publish a full-day hold while we wait. Validate its
	// expiration against the time of the locked read, not the queue entry.
	readStart := time.Now()
	now := clock()
	p := loadPause(path, now)
	pauseEvent("rload", readStart, nil)
	releaseTimed(lock, "r", readStart)
	if p.Code == "" {
		return nil
	}
	var problem *Problem
	if p.Manual {
		problem = newProblem(6, p.Code, p.reason()+"。本机已暂停查数，未发出新请求，请管理员先确认恢复。").withRecovery(p.Status, "contact_admin", 0)
	} else {
		seconds := int((p.Until - now.UnixMilli() + 999) / 1000)
		problem = newProblem(6, p.Code, fmt.Sprintf("%s。本机未发出新请求，请至少等待 %d 秒后再试。", p.reason(), seconds)).withRecovery(p.Status, "wait", seconds)
	}
	problem.Recovery.Local = true
	return problem
}

// Never mask the real failure with an error writing the optional local cache.
// Serialize writers; a slower short backoff must not shorten a longer one.
func savePause(failure *Problem, now time.Time, manualDelay int) bool {
	r := failure.Recovery
	if r == nil || (r.Action != "wait" && r.Action != "contact_admin") {
		return false
	}
	p := readPause{Code: failure.Code, Status: r.HTTPStatus, Manual: r.Action == "contact_admin"}
	if p.reason() == "" {
		return false
	}
	seconds := r.RetryAfterSeconds
	if p.Manual {
		seconds = min(maxPauseSeconds, max(60, manualDelay))
		if p.Code == "RATE_LIMITED" || p.Code == "BI_UNAVAILABLE" || p.Code == "BI_QUERY_BUSY" {
			seconds = maxPauseSeconds
		}
	}
	if seconds < 1 || seconds > maxPauseSeconds {
		return false
	}
	p.Until = now.Add(time.Duration(seconds) * time.Second).UnixMilli()
	path := pausePath()
	if path == "" {
		pauseEvent("path", now, os.ErrInvalid)
		return false
	}
	started := time.Now()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		pauseEvent("mkdir", started, err)
		return false
	}
	pauseEvent("mkdir", started, nil)
	lock := lockPause(path, true)
	if lock == nil {
		return false
	}
	defer releaseTimed(lock, "w", time.Now())
	// Concurrent responses can arrive out of order. A "wait" response
	// never supersedes a manual intervention or shortens a longer hold.
	started = time.Now()
	previous := loadPause(path, time.Now())
	pauseEvent("wload", started, nil)
	if previous.Manual != p.Manual {
		until := max(previous.Until, p.Until)
		if previous.Manual {
			p = previous
		}
		p.Until = until
	} else if previous.Until >= p.Until {
		pauseEvent("covered", started, nil)
		return true
	}
	started = time.Now()
	f, err := os.CreateTemp(filepath.Dir(path), ".read-pause-")
	pauseEvent("create", started, err)
	if err != nil {
		return false
	}
	defer func() {
		start := time.Now()
		err := os.Remove(f.Name())
		if os.IsNotExist(err) {
			err = nil
		}
		pauseEvent("cleanup", start, err)
	}()
	started = time.Now()
	err = json.NewEncoder(f).Encode(p)
	pauseEvent("encode", started, err)
	started = time.Now()
	closeErr := f.Close()
	pauseEvent("close", started, closeErr)
	return err == nil && closeErr == nil && replacePause(f.Name(), path) == nil
}

// Windows can return access denied when a reader lacks delete sharing.
// Retry only the local replacement of a writable regular record. Keep
// the original deadline and writer lock, and never remove the old file.
func replacePause(from, path string) error {
	started := time.Now()
	err := os.Rename(from, path)
	pauseEvent("rename", started, err)
	for _, delay := range []time.Duration{5, 10, 20} {
		if runtime.GOOS != "windows" || !errors.Is(err, os.ErrPermission) {
			break
		}
		info, statErr := os.Lstat(path)
		if statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0200 == 0 {
			break
		}
		time.Sleep(delay * time.Millisecond)
		started = time.Now()
		err = os.Rename(from, path)
		pauseEvent("retry", started, err)
	}
	return err
}
