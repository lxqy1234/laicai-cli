package desktop

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofrs/flock"
)

// Old and new CLI processes must still lock the same byte of the same file.
func TestWindowsPauseLockCompatibility(t *testing.T) {
	const budget = 1500 * time.Millisecond
	for _, tc := range []struct {
		name                 string
		oldWriter, newWriter bool
	}{
		{"read_read", false, false},
		{"read_write", false, true},
		{"write_read", true, false},
		{"write_write", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "read-pause")
			name := path + ".lock"
			old := flock.New(name)
			tryOld := old.TryRLock
			if tc.oldWriter {
				tryOld = old.TryLock
			}
			synctest.Test(t, func(t *testing.T) {
				// A missing file or a handle left open without delete sharing
				// prevents the round trip. Never unlink the shared lock file.
				checkClosed := func() {
					t.Helper()
					if os.Rename(name, name+".check") != nil || os.Rename(name+".check", name) != nil {
						t.Fatal("pause lock missing or handle still open")
					}
				}
				shared := !tc.oldWriter && !tc.newWriter
				if ok, err := tryOld(); err != nil || !ok {
					t.Fatal("cannot acquire legacy lock")
				}
				start := time.Now()
				current := lockPause(path, tc.newWriter)
				elapsed := time.Since(start)
				if current != nil && current.Unlock() != nil {
					t.Error("new unlock failed")
				}
				if old.Unlock() != nil {
					t.Fatal("legacy unlock failed")
				}
				if (current != nil) != shared || (shared && elapsed != 0) || (!shared && elapsed != budget) {
					t.Fatalf("wrong new lock admission or deadline: elapsed=%v", elapsed)
				}
				checkClosed()

				current = lockPause(path, tc.newWriter)
				if current == nil {
					t.Fatal("cannot acquire new lock")
				}
				ok, err := tryOld()
				if oldErr, newErr := old.Unlock(), current.Unlock(); oldErr != nil || newErr != nil {
					t.Fatal("reverse unlock failed")
				}
				if err != nil || ok != shared {
					t.Fatal("wrong legacy lock admission")
				}
				checkClosed()

				if shared {
					return
				}
				// Release between retry ticks, including the observed stall
				// and a late release with several polls left before timeout.
				for _, held := range []time.Duration{27 * time.Millisecond, 548 * time.Millisecond, 1477 * time.Millisecond} {
					if ok, err := tryOld(); err != nil || !ok {
						t.Fatal("cannot reacquire legacy lock")
					}
					start = time.Now()
					time.AfterFunc(held, func() {
						if old.Unlock() != nil {
							t.Error("legacy release failed")
						}
					})
					current = lockPause(path, tc.newWriter)
					elapsed = time.Since(start)
					if current == nil || current.Unlock() != nil || elapsed < held || elapsed >= budget {
						t.Fatalf("did not acquire after legacy release within budget: held=%v elapsed=%v", held, elapsed)
					}
					checkClosed()
				}
			})
		})
	}
}
