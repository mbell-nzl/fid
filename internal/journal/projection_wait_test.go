package journal

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
)

func TestWaitingReadAndWrite(t *testing.T) {
	t.Parallel()
	for _, timeout := range []bool{false, true} {
		name := "released after old bound"
		if timeout {
			name = "past new bound"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, conn := newIdempotencyWorkspace(t)
			migrations := testProjectMigrationsFS(t)
			held, err := acquireLedgerLock(config.LedgerDir(root), LockOwner{Command: "normal write"}, defaultLockOptions())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = held.release() }()
			// Append without projecting so this read must catch up under the lock.
			if _, err := AppendEvent(held, scaleIssueCreatedEvent(1, 1, 1)); err != nil {
				t.Fatal(err)
			}
			closeProjectDB(t, conn)
			// Exercise the real retry loop and 30-second default on virtual time.
			// Setup stays outside the bubble so journal dates use the real clock.
			synctest.Test(t, func(t *testing.T) {
				read, write := make(chan error, 1), make(chan error, 1)
				began := time.Now()
				go func() { _, err := EnsureProjectionFresh(root, migrations); read <- err }()
				go func() {
					write <- WithLock(root, LockOwner{Command: "queued writer"}, func(*WriteLock) error { return nil })
				}()
				if !timeout {
					time.Sleep(6 * time.Second)
					if err := held.release(); err != nil {
						t.Fatal(err)
					}
				}
				for _, ch := range []chan error{read, write} {
					err := <-ch
					if timeout {
						var unavailable *LockUnavailableError
						if !errors.As(err, &unavailable) || time.Since(began) != 30*time.Second {
							t.Errorf("expected bounded lock refusal: %v", err)
						}
					} else if err != nil {
						t.Errorf("waiting operation: %v", err)
					}
				}
			})
		})
	}
}
