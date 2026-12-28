package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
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

func pausedRead(now time.Time) *Problem {
	p := loadPause(pausePath(), now)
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
// Serialize only writers; a slower short backoff must not shorten a longer one.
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
	if path == "" || os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return false
	}
	lock := flock.New(path + ".lock")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if acquired, err := lock.TryLockContext(ctx, 5*time.Millisecond); err != nil || !acquired {
		return false
	}
	defer lock.Unlock()
	// Concurrent responses can arrive out of order. A "wait" response
	// never supersedes a manual intervention or shortens a longer hold.
	previous := loadPause(path, time.Now())
	if previous.Manual != p.Manual {
		until := max(previous.Until, p.Until)
		if previous.Manual {
			p = previous
		}
		p.Until = until
	} else if previous.Until >= p.Until {
		return true
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".read-pause-")
	if err != nil {
		return false
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(p)
	closeErr := f.Close()
	return err == nil && closeErr == nil && os.Rename(f.Name(), path) == nil
}
