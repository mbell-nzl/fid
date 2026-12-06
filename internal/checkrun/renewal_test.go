package checkrun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/holdwork"
	"github.com/mbell-nzl/fid/internal/journal"
)

func TestSlowRenewalLeavesAnIntervalForOtherWriters(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	if err := os.MkdirAll(config.LedgerDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const interval = 50 * time.Millisecond
	var released time.Time
	renewals := 0
	lost := &holdwork.Refusal{Code: "hold-not-current", Message: "taken over"}
	renew := func() error {
		renewals++
		if !released.IsZero() {
			gap := time.Since(released)
			t.Logf("renewal %d requested the write lock %s after release", renewals, gap)
			if gap < interval {
				return fmt.Errorf("renewal requested the write lock after %s; want at least %s for other writers", gap, interval)
			}
		}
		if renewals == 3 {
			return lost
		}
		err := journal.WithLock(root, journal.LockOwner{Command: "slow check renewal"}, func(*journal.WriteLock) error {
			// Force a renewal to outlast its interval, as a slow freshness scan
			// and durable write can under load. A ticker queues another renewal
			// while this lock is held, leaving no interval for a waiting takeover.
			acquired := time.Now()
			time.Sleep(2 * interval)
			t.Logf("renewal %d held the write lock for %s", renewals, time.Since(acquired))
			return nil
		})
		released = time.Now()
		return err
	}
	got, err := ExecuteProcess(context.Background(), ProcessOptions{
		Root: root, Definition: Definition{Run: []string{binary, "-test.run=^TestCheckProcessHelper$", "--", "--check-helper", "sleep"}, Timeout: time.Minute},
		Environment: coverEnvironment(t, append(environment(), "XDG_CONFIG_HOME="+t.TempDir())), RenewInterval: interval, Renew: renew,
	})
	if err != nil || !errors.Is(got.StopError, lost) || got.Outcome != "cancelled" || renewals != 3 {
		t.Fatalf("slow renewal: outcome=%s, renewals=%d, stop=%v, error=%v", got.Outcome, renewals, got.StopError, err)
	}
	if _, err := os.Stat(filepath.Join(config.LedgerDir(root), "write.lock")); !os.IsNotExist(err) {
		t.Fatalf("renewal left the write lock held: %v", err)
	}
}
