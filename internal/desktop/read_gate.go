package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/gofrs/flock"
)

const (
	maxReads    = 4
	maxReadWait = 4 * time.Second
)

// A slot covers the entire operation (including schema -> query). The channel
// wakes goroutines immediately in a shared process. OS locks also cover
// independent WorkBuddy processes and are released even if a process dies.
var processReads = make(chan struct{}, maxReads)

func localFailure(exit int, code, message, action string, seconds int) *Problem {
	p := newProblem(exit, code, message).withRecovery(0, action, seconds)
	p.Recovery.Local = true
	return p
}

func readWaitError(ctx context.Context) *Problem {
	if ctx.Err() == context.Canceled {
		return localFailure(6, "REQUEST_CANCELLED", "已取消本机排队，未发送请求。", "cancelled", 0)
	}
	if ctx.Err() == context.DeadlineExceeded {
		return localFailure(6, "READ_TIMEOUT", "本机等待时间已用完，未发送请求。", "wait", 1)
	}
	return localFailure(6, "READ_QUEUE_FULL", "本机并发查数已满，等待超时，未发送请求。请稍后再查。", "wait", 1)
}

func readSlot(ctx context.Context, maxWait time.Duration) (release func(), waited bool, err error) {
	path := pausePath()
	if path == "" || os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return nil, false, gateUnavailable
	}
	wait, cancel := context.WithTimeout(ctx, maxWait)
	defer cancel()
	select {
	case processReads <- struct{}{}:
	default:
		waited = true
		select {
		case processReads <- struct{}{}:
		case <-wait.Done():
			return nil, true, readWaitError(ctx)
		}
	}
	defer func() {
		if release == nil {
			<-processReads
		}
	}()
	// Don't unlink lock files: another process may already hold the inode.
	delay := 4 * time.Millisecond
	started := time.Now()
	attempts := 0
	defer func() {
		pauseEvent("slot"+strconv.Itoa(os.Getpid()%maxReads), started, err)
		pauseEvent("tries"+strconv.Itoa(attempts), started, nil)
	}()
	for {
		if wait.Err() != nil {
			return nil, waited, readWaitError(ctx)
		}
		for i := 0; i < maxReads; i++ {
			slot := (os.Getpid() + i) % maxReads
			name := path + ".slot-" + strconv.Itoa(slot)
			// Some operating systems will also flock a directory. It is not
			// a valid shared slot file, nor is a symlink or named pipe.
			if info, e := os.Lstat(name); e == nil && !info.Mode().IsRegular() {
				return nil, waited, gateUnavailable
			}
			lock := flock.New(name)
			attempts++
			ok, e := lock.TryLock()
			if e != nil {
				return nil, waited, gateUnavailable
			}
			if ok {
				return func() {
					_ = lock.Unlock()
					<-processReads
				}, waited, nil
			}
		}
		waited = true
		select {
		case <-wait.Done():
			return nil, true, readWaitError(ctx)
		case <-time.After(delay):
			delay = min(2*delay, 32*time.Millisecond)
		}
	}
}

var gateUnavailable = localFailure(1, "READ_GATE_UNAVAILABLE", "无法在系统缓存目录协调并发，未发送请求。请检查本机缓存目录和文件权限。", "check_local", 0)
