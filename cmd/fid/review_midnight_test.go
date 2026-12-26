package main

import (
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

//nolint:paralleltest // Controls the default review fixture's wall clock.
func TestReviewFixtureAcrossUTCMidnight(t *testing.T) {
	now := time.Date(2026, 11, 8, 23, 59, 59, 0, time.UTC)
	controlReviewFixtureWallClock(t, func() time.Time { return now })
	f, task := canonicalReviewFixtureWithLane(t, "assured")
	lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
	f.workspace = gittest.AddWorktree(t, f.workspace)
	claimed := selectionNext(t, f, "agent:reviewer")
	assertReviewWork(t, claimed, task, "separate")
	hold := claimed["hold"].(map[string]any)["id"].(string)
	if got := mustReadLastJournalEvent(t, f.workspace).OccurredAt; !got.Equal(now) {
		t.Fatalf("review claim occurred at %v, want %v", got, now)
	}
	now = now.Add(time.Second)
	createReviewFixtureTask(t, f, "New work", "other", nil)
	if got := mustReadLastJournalEvent(t, f.workspace).OccurredAt; !got.Equal(now) {
		t.Fatalf("new task event occurred at %v, want %v", got, now)
	}
	// A later write in the reviewer worktree must use the same new date.
	lifecycleResult(t, f.run("--json", "heartbeat", "--hold", hold, "--actor", "agent:reviewer"), "hold.heartbeat")
	if got := mustReadLastJournalEvent(t, f.workspace).OccurredAt; !got.Equal(now) {
		t.Fatalf("heartbeat occurred at %v, want %v", got, now)
	}
	if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
	assertReviewWork(t, selectionNext(t, f, "agent:reviewer"), task, "separate")
	assertUnavailableReviewKeepsWorktree(t, f, task)
}

//nolint:paralleltest // Controls the default review fixture's wall clock.
func TestDoneFixtureAcrossUTCMidnight(t *testing.T) {
	now := time.Date(2026, 11, 8, 23, 59, 59, 0, time.UTC)
	controlReviewFixtureWallClock(t, func() time.Time { return now })
	f, task := canonicalReviewFixtureWithLane(t, "assured")
	lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
	facts := doneFacts(t, f, task)
	facts.PR.Body = "No rollback section"
	refused := runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher")
	assertJSONFailureCode(t, refused.stderr, "task.done", "done-separate-review-required")
	now = now.Add(time.Second)
	waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", "standard"))
	fields, _ := lifecycleResult(t, runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher"), "task.done")
	if got := fields["completion"].(map[string]any)["at"]; got != now.Format(time.RFC3339) {
		t.Fatalf("completion at %v, want %v", got, now)
	}
	if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	if shown["issue"].(map[string]any)["status"] != "done" {
		t.Fatalf("completion not replayed: %v", shown)
	}
}

func controlReviewFixtureWallClock(t *testing.T, clock func() time.Time) {
	t.Helper()
	previous := reviewFixtureWallClock
	reviewFixtureWallClock = clock
	t.Cleanup(func() { reviewFixtureWallClock = previous })
}
