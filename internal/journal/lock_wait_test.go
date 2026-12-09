package journal

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestDefaultLockWaitBound(t *testing.T) {
	t.Parallel()
	for _, release := range []time.Duration{6 * time.Second, 29 * time.Second, 31 * time.Second} {
		t.Run(release.String(), func(t *testing.T) {
			t.Parallel()
			root := gittest.NewWorkspace(t)
			dir := config.LedgerDir(root)
			mustMkdirAll(t, dir)
			held, err := acquireLedgerLock(config.LedgerDir(root), LockOwner{Command: "holder"}, defaultLockOptions())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = held.release() }()
			start := time.Now()
			elapsed := time.Duration(0)
			options := defaultLockOptions()
			options.now = func() time.Time { return start.Add(elapsed) }
			options.sleep = func(d time.Duration) {
				elapsed += d
				if elapsed >= release {
					_ = held.release()
				}
			}
			err = withLockOptions(root, LockOwner{Command: "waiter"}, options, func(*WriteLock) error { return nil })
			if release < 30*time.Second {
				if err != nil || elapsed < release {
					t.Fatalf("released at %s, waited %s: %v", release, elapsed, err)
				}
			} else {
				var unavailable *LockUnavailableError
				if !errors.As(err, &unavailable) || elapsed != 30*time.Second {
					t.Fatalf("bound: waited %s: %v", elapsed, err)
				}
				if _, err := os.Stat(filepath.Join(dir, lockDirectoryName)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
