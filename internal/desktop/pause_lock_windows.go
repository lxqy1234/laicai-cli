package desktop

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

type pauseLock struct{ file *os.File }

// A single atomic replacement on a busy Windows host can exceed 200 ms.
// Only contenders for the local pause record wait; HTTP is never retried.
const windowsPauseLockBudget = 1500 * time.Millisecond

// Keep a single synchronous handle while contending for the same first byte
// as older clients. Reopening the file on every poll can stall under I/O load.
func acquirePauseLock(name string, exclusive bool) *pauseLock {
	deadline := time.Now().Add(windowsPauseLockBudget)
	file, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil
	}
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	handle := windows.Handle(file.Fd())
	for {
		err = windows.LockFileEx(handle, flags, 0, 1, 0, &windows.Overlapped{})
		if err == nil {
			return &pauseLock{file}
		}
		// Recheck once on waking, even if a busy host delayed the timer.
		// Never wait again past the deadline or retry a file access error.
		left := time.Until(deadline)
		if err != windows.ERROR_LOCK_VIOLATION || left <= 0 {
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
