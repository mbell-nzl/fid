package backup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestBackupTimeoutRemainsVisibleUntilSuccess(t *testing.T) {
	t.Parallel()
	ledger := newHealthLedger(t, healthNow.Add(-time.Hour))
	ledger.setTarget()
	for attempt := 1; attempt <= 2; attempt++ {
		record := Record{Schema: RecordSchema, StartedAt: stamp(healthNow)}
		cause := failure(KindTargetUnreachable, fmt.Errorf("git: %w", context.DeadlineExceeded), "the backup repository is unreachable")
		err := finish(ledger.recordPath(), &record, healthNow, cause)
		var failed *Error
		if !errors.As(err, &failed) || failed.Kind != Kind("timeout") || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timeout failure = %v, want recorded timeout", err)
		}
		health, err := ReadHealth(HealthOptions{WorkspaceRoot: ledger.root, Environment: ledger.environment(), Now: healthNow})
		if err != nil || health.ConsecutiveFailures != attempt || !slices.Contains(health.Reasons, ReasonLastBackupFailed) ||
			health.Latest == nil || health.Latest.Failure == nil || health.Latest.Failure.Kind != Kind("timeout") {
			t.Fatalf("health after timeout %d = %+v, %v", attempt, health, err)
		}
	}
	record := Record{Schema: RecordSchema, StartedAt: stamp(healthNow), Outcome: OutcomeUnchanged}
	if err := finish(ledger.recordPath(), &record, healthNow, nil); err != nil {
		t.Fatal(err)
	}
	health, err := ReadHealth(HealthOptions{WorkspaceRoot: ledger.root, Environment: ledger.environment(), Now: healthNow})
	if err != nil || health.ConsecutiveFailures != 0 || health.State != HealthCurrent {
		t.Fatalf("health after success = %+v, %v", health, err)
	}
}

func TestBackupTimeoutMustBeRecordedAndCleanedUpBeforeItCanBePassed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		detail error
		path   func(*testing.T) string
		kind   Kind
	}{
		{
			name: "unwritable record", detail: context.DeadlineExceeded,
			path: func(t *testing.T) string { return t.TempDir() }, kind: KindInternal,
		},
		{
			name:   "process group cleanup failed",
			detail: errors.Join(context.DeadlineExceeded, &gitCleanupError{err: errors.New("cleanup failed")}),
			path:   func(t *testing.T) string { return filepath.Join(t.TempDir(), RecordFileName) }, kind: KindTargetUnreachable,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			record := Record{Schema: RecordSchema, StartedAt: stamp(healthNow)}
			cause := failure(KindTargetUnreachable, tc.detail, "the backup repository is unreachable")
			err := finish(tc.path(t), &record, healthNow, cause)
			var failed *Error
			if !errors.As(err, &failed) || failed.Kind != tc.kind {
				t.Fatalf("timeout = %v, want kind %s", err, tc.kind)
			}
		})
	}
}
