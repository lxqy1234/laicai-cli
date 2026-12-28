//go:build !windows

package desktop

import (
	"context"

	"github.com/gofrs/flock"
)

type pauseLock = flock.Flock

func acquirePauseLock(name string, exclusive bool) *pauseLock {
	lock := flock.New(name)
	try := lock.TryRLockContext
	if exclusive {
		try = lock.TryLockContext
	}
	ctx, cancel := context.WithTimeout(context.Background(), pauseLockBudget)
	defer cancel()
	if ok, err := try(ctx, pauseLockPoll); err != nil || !ok {
		return nil
	}
	return lock
}
