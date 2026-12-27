package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestDoneReconcilesInterruptedAssuredDefaultUpdate(t *testing.T) {
	t.Parallel()
	f, task, _ := behindJudgeFixtureForLane(t, "assured")
	approveSuccess(t, approveForTest(f, task, task+"\n", true))
	facts := doneFacts(t, f, task)
	before, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	moveConflictDefault(t, f, false)
	taken, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold := taken["hold"].(map[string]any)["id"].(string)
	runGitForTest(t, f.workspace, "merge", "--no-edit", "origin/trunk")
	args := []string{"--json", "done", task, "--actor", "agent:finisher"}
	// A live update is still the builder's work.
	got := runDone(t, f, doneRunner(t, facts, nil), args...)
	assertJSONFailureCode(t, got.stderr, "task.done", "done-task-not-in-review")
	lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--interrupted", "--reason", "PR confirmation interrupted", "--idempotency-key", "park-update"), "hold.park")
	// A merged PR with CI pending restores the previous hand-off reservation.
	pending := facts
	ci := *facts.CI
	ci.Runs = ci.Runs[:0]
	pending.CI = &ci
	got = runDone(t, f, doneRunner(t, pending, nil), args...)
	assertJSONFailureCode(t, got.stderr, "task.done", "done-ci-waiting")
	after, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	if after["issue"].(map[string]any)["status"] != "in_review" || after["handoff"].(map[string]any)["id"] != before["handoff"].(map[string]any)["id"] {
		t.Fatalf("original review reservation not restored: %v", after)
	}
	if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
	completed, _ := lifecycleResult(t, runDone(t, f, doneRunner(t, facts, nil), args...), "task.done")
	if completed["status"] != "done" || completed["completion"].(map[string]any)["handoff_id"] != before["handoff"].(map[string]any)["id"] {
		t.Fatalf("did not complete original hand-off: %v", completed)
	}
	archive := filepath.Join(t.TempDir(), "restored-update.zip")
	lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
	target := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(target, "--json", "export", "import", archive, "--repository", target, "--idempotency-key", "restore-update"), "export.import")
	shown, _ := lifecycleResult(t, executeCommandForTest(target, "--json", "show", task), "issue.show")
	if shown["issue"].(map[string]any)["status"] != "done" || shown["handoff"].(map[string]any)["id"] != before["handoff"].(map[string]any)["id"] {
		t.Fatalf("import did not preserve the original completed hand-off: %v", shown)
	}
}

func TestDoneInterruptedAssuredUpdateRefusals(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"open", "different merged tree", "takeover"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			f, task, _ := behindJudgeFixtureForLane(t, "assured")
			approveSuccess(t, approveForTest(f, task, task+"\n", true))
			facts := doneFacts(t, f, task)
			moveConflictDefault(t, f, false)
			taken, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
			hold := taken["hold"].(map[string]any)["id"].(string)
			lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--interrupted", "--reason", "Interrupted", "--idempotency-key", "park"), "hold.park")
			want := "done-not-merged"
			switch scenario {
			case "open":
				facts.PR.State, facts.PR.Merged, facts.PR.MergedAt, facts.PR.MergeCommit = "OPEN", false, nil, ""
			case "different merged tree":
				facts.HeadTree = strings.Repeat("b", 40)
				want = "done-handoff-required"
			case "takeover":
				taken, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--reason", "Investigate merged work"), "task.takeover")
				lifecycleResult(t, f.run("--json", "park", "--hold", taken["hold_id"].(string), "--actor", "human:mark", "--interrupted", "--reason", "Pause investigation", "--idempotency-key", "park-person"), "hold.park")
				want = "done-task-not-in-review"
			}
			before := startEventCount(t, f.workspace)
			got := runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher")
			assertJSONFailureCode(t, got.stderr, "task.done", want)
			if startEventCount(t, f.workspace) != before {
				t.Fatal("refused reconciliation changed the ledger")
			}
		})
	}
}

// Admission must refuse an otherwise coherent state restoration without the
// original hand-off's merge receipt, even if a caller bypasses the done path.
func TestRestoredDefaultUpdateRequiresRecordedMerge(t *testing.T) {
	t.Parallel()
	f, task, _ := behindJudgeFixtureForLane(t, "assured")
	moveConflictDefault(t, f, false)
	taken, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold := taken["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--interrupted", "--reason", "Offline", "--idempotency-key", "park"), "hold.park")
	conn, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	pending, err := journal.ReadPendingAssuredUpdate(conn, task)
	if err != nil || pending == nil {
		t.Fatalf("missing interrupted update: %v %v", pending, err)
	}
	now := f.clock().UTC().Truncate(time.Second)
	stamp := now.Format(time.RFC3339)
	aggregate := journal.Aggregate{Type: "task", ID: task}
	aggregate.Sequence, err = journal.NextAggregateSequence(filepath.Join(config.LedgerDir(f.workspace), config.JournalDirName), aggregate)
	if err != nil {
		t.Fatal(err)
	}
	effects := []journal.Effect{
		{Op: "update", Table: "holds", PK: map[string]any{"id": pending.ParkedHold}, Values: map[string]any{"kept": false}, Preconditions: map[string]any{"kept": true, "end_reason": "interrupted"}},
		{Op: "update", Table: "holds", PK: map[string]any{"id": pending.PriorHold}, Values: map[string]any{"kept": true, "rework_at": nil}, Preconditions: map[string]any{"kept": false, "end_reason": "review", "rework_at": pending.ReworkAt}},
		{Op: "update", Table: "issues", PK: map[string]any{"id": task}, Values: map[string]any{"status": "in_review", "revision": pending.Revision + 1, "updated_at": stamp}, Preconditions: map[string]any{"status": "in_progress", "revision": pending.Revision}},
	}
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "task.default-update-restored", CommandName: "task.done", OccurredAt: now, Aggregate: aggregate, ActorV2: journal.EventActor{ActorType: "agent", ActorID: "builder", Producer: "fid-standalone", ProvenanceRef: "test"}, Effects: effects}
	before := readAllPolicyJournal(t, f.workspace)
	err = journal.WithLock(f.workspace, journal.LockOwner{Command: "test"}, func(lock *journal.WriteLock) error {
		_, err := journal.CommitEvent(lock, conn, event)
		return err
	})
	if err == nil || readAllPolicyJournal(t, f.workspace) != before {
		t.Fatalf("restoration without a recorded merge admitted: %v", err)
	}
	peek, _ := lifecycleResult(t, f.run("--json", "next"), "next.get")
	if peek["kind"] != "resume" {
		t.Fatalf("refused append changed the pending update: %v", peek)
	}
}
