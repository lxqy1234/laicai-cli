package desktop

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

type pauseLock struct{ file *os.File }

// Keep a single synchronous handle while contending for the same first byte
// as older clients. Reopening the file on every poll can stall under I/O load.
func acquirePauseLock(name string, exclusive bool) *pauseLock {
	start := time.Now()
	deadline := start.Add(pauseLockBudget)
	file, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	pauseEvent("open", start, err)
	if err != nil {
		return nil
	}
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	handle := windows.Handle(file.Fd())
	start = time.Now()
	for {
		err = windows.LockFileEx(handle, flags, 0, 1, 0, &windows.Overlapped{})
		if err == nil {
			pauseEvent("acquire", start, nil)
			return &pauseLock{file}
		}
		// Recheck once on waking, even if a busy host delayed the timer.
		// Never wait again past the deadline or retry a file access error.
		left := time.Until(deadline)
		if err != windows.ERROR_LOCK_VIOLATION || left <= 0 {
			if err == windows.ERROR_LOCK_VIOLATION {
				err = context.DeadlineExceeded
			}
			pauseEvent("acquire", start, err)
			_ = file.Close()
			return nil
		}
		time.Sleep(min(pauseLockPoll, left))
	}
}

func (l *pauseLock) Unlock() error {
	err := windows.UnlockFileEx(windows.Handle(l.file.Fd()), 0, 1, 0, &windows.Overlapped{})
	return errors.Join(err, l.file.Close())
}
