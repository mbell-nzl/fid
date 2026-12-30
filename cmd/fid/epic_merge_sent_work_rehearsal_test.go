//go:build fid_epic_rehearsal

package main

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/completionrecord"
	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalEpicTaskMergeOrdinaryRoutes(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"pending", "mismatched"} {
		t.Run(outcome, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			ctx := context.Background()
			attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
			if err != nil {
				t.Fatal(err)
			}
			m.mergedResponse(attempt)
			if outcome == "mismatched" {
				m.remote["pr"].(map[string]any)["baseRefName"] = "trunk"
				o, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
				if err == nil || o.ID == "" || o.InEpic {
					t.Fatalf("expected uncounted merge: %+v, %v", o, err)
				}
			}
			assertSentWorkRoutesRefused(t, m, attempt)
			withdrawTestRun(t, m.f, m.epic)
			assertSentWorkRoutesRefused(t, m, attempt)
			if outcome == "pending" {
				o, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
				if err != nil || !o.InEpic {
					t.Fatalf("ordinary routes interfered with observation: %+v, %v", o, err)
				}
				if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
					t.Fatalf("rebuild: %#v", rebuilt)
				}
				assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
			}
		})
	}
}

func assertSentWorkRoutesRefused(t *testing.T, m *epicPermitFixture, attempt epicmerge.Attempt) {
	t.Helper()
	original := commandResultFields(t, m.f, "show", m.task)
	before := startEventCount(t, m.f.workspace)
	hold := original["kept"].(map[string]any)["hold_id"].(string)
	for _, args := range [][]string{
		{"--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "sent-start"},
		{"--json", "heartbeat", "--hold", hold, "--actor", "agent:builder"},
		{"--json", "park", "--hold", hold, "--actor", "agent:builder", "--interrupted", "--reason", "Delayed park", "--idempotency-key", "sent-park"},
	} {
		got := m.f.run(args...)
		if got.err == nil || !strings.Contains(got.stderr, "hold-not-current") {
			t.Errorf("sent hold accepted %s: %#v", args[1], got)
		}
	}
	handoff := runEpicTargetHandoff(t, m.f, doneRunner(t, m.facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "sent-handoff", "--pr", m.request.PR)
	if handoff.err == nil || !strings.Contains(handoff.stderr, "hold-not-current") {
		t.Errorf("sent hold accepted another hand-off: %#v", handoff)
	}
	claimed, _ := lifecycleResult(t, m.f.run("--json", "next", "--claim", "--epic", m.epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	assertNoRunReviewWork(t, claimed)
	// Use a separate stub of an ordinary merge to exercise both the
	// public completion and the ordinary merge-record admission routes.
	facts := m.facts
	pr := *facts.PR
	facts.PR = &pr
	facts.PR.BaseRef = "trunk"
	markTargetMerged(t, m.f, &facts, m.request.Head)
	assertRunCannotFinish(t, m.f, m.task, m.request.HandoffID, m.request.Target.Branch, facts)
	assertRunTargetRefusesMergeObservation(t, m.f, m.task, m.request.HandoffID, m.request.Target.Branch, facts)
	p := attempt.Permit
	at := m.f.clock().UTC().Truncate(time.Second)
	intent := mergerecord.Intent{ID: "AMI-dry-run", TaskID: m.task, HandoffID: m.request.HandoffID, Head: m.request.Head, Actor: "agent:loop",
		At: at.Format(time.RFC3339), AttemptKey: "ordinary-attempt", SourceRef: p.Default.Ref, DefaultCommit: p.Default.Commit, Policy: p.Policy, Binding: p.Binding}
	event := mergeAdmissionEvent(at, "merge.automatic-recorded", "merge.record", "merge-intent", intent.ID, "automatic_merge_intents",
		map[string]any{"task_id": m.task, "handoff_id": intent.HandoffID, "head": intent.Head, "record_json": mergeAdmissionJSON(t, intent)})
	if err := epicDryRun(t, m, event); err == nil || !strings.Contains(err.Error(), m.request.Target.Branch) {
		t.Errorf("journal admitted ordinary merge send: %v", err)
	}
	assertSentReturnEventsRefused(t, m, attempt, hold)
	assertSentCompletionEventRefused(t, m, attempt, hold)
	after := commandResultFields(t, m.f, "show", m.task)
	if startEventCount(t, m.f.workspace) != before || !reflect.DeepEqual(original["issue"], after["issue"]) ||
		!reflect.DeepEqual(original["handoff"], after["handoff"]) || !reflect.DeepEqual(original["kept"], after["kept"]) ||
		!reflect.DeepEqual(original["epic_merge"], after["epic_merge"]) {
		t.Error("ordinary routes changed sent work")
	}
}

func assertSentReturnEventsRefused(t *testing.T, m *epicPermitFixture, attempt epicmerge.Attempt, hold string) {
	t.Helper()
	p := attempt.Permit
	at := m.f.clock().UTC().Truncate(time.Second)
	record := defaultconflict.Record{Evidence: defaultconflict.Evidence{Cause: "default-conflict", DefaultRef: p.Default.Ref, DefaultCommit: p.Default.Commit,
		HandoffID: m.request.HandoffID, Head: m.request.Head, ConflictingPaths: []string{"work.go"}},
		Binding: fingerprint.Result{Algorithm: p.Binding.Algorithm, Fingerprint: p.Binding.Fingerprint, Base: p.Binding.Base, Head: p.Binding.Head}}
	conn, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, conn)
	effects, err := journal.DefaultConflictEffects(conn, m.task, hold, "DFC-dry-run", record, at)
	if err != nil {
		t.Fatal(err)
	}
	event := mergeAdmissionEvent(at, "task.default-conflict", "next.claim", "default-conflict", "DFC-dry-run", effects[0].Table, effects[0].Values)
	event.Effects = effects
	if err := journal.DryRunProjectEvent(conn, event); err == nil || !strings.Contains(err.Error(), m.request.Target.Branch) {
		t.Errorf("journal admitted ordinary default return: %v", err)
	}
	h, err := reviewrecord.LatestHandoff(conn, m.task)
	if err != nil {
		t.Fatal(err)
	}
	// A delayed unchanged-review return must fail on its reservation gate
	// before considering the selected round's verdict or finding history.
	event, err = journal.ReviewReturnEvent(conn, h, p.ReviewIDs[0], "agent:loop", at)
	if err != nil {
		t.Fatal(err)
	}
	if err := journal.DryRunProjectEvent(conn, event); err == nil || !strings.Contains(err.Error(), "no review or merge under way") {
		t.Errorf("journal failed to stop unchanged-review return at its reservation gate: %v", err)
	}
}

func assertSentCompletionEventRefused(t *testing.T, m *epicPermitFixture, attempt epicmerge.Attempt, hold string) {
	t.Helper()
	at := m.f.clock().UTC().Truncate(time.Second)
	state, revision := taskState(t, m.f, m.task)
	// A completion cannot obtain an ordinary merge and CI receipt for sent
	// epic work. It must fail at the run gate before consulting those IDs.
	r := completionrecord.Record{ID: "CMP-dry-run", TaskID: m.task, HandoffID: m.request.HandoffID, MergeID: "MRG-dry-run",
		ObservedCIResultIDs: []string{"CI-dry-run"}, CIResultIDs: []string{"CI-dry-run"}, RoundIDs: attempt.Permit.ReviewIDs[:2],
		Fingerprint: attempt.Permit.Binding, RollbackPresent: true, Actor: "agent:loop", At: at.Format(time.RFC3339)}
	event := mergeAdmissionEvent(at, "task.finished", "task.done", "task", m.task, "completions",
		map[string]any{"task_id": m.task, "handoff_id": r.HandoffID, "merge_id": r.MergeID, "record_json": mergeAdmissionJSON(t, r)})
	event.Effects[0].PK["id"] = r.ID
	event.Effects = append(event.Effects,
		journal.Effect{Op: "update", Table: "issues", PK: map[string]any{"id": m.task}, Values: map[string]any{"status": "done", "revision": int(revision) + 1, "updated_at": r.At}, Preconditions: map[string]any{"status": state, "revision": int(revision)}},
		journal.Effect{Op: "update", Table: "holds", PK: map[string]any{"id": hold}, Values: map[string]any{"kept": false}, Preconditions: map[string]any{"kept": true}})
	if err := epicDryRun(t, m, event); err == nil || !strings.Contains(err.Error(), m.request.Target.Branch) {
		t.Errorf("journal failed to stop ordinary task completion at its run gate: %v", err)
	}
}

// A lane raise changes the plan and a waiver changes future gates. Neither
// changes the earlier attempt's immutable permission or its reservation.
func TestPreApprovalRehearsalEpicTaskMergeLaneDecisions(t *testing.T) {
	t.Parallel()
	for _, decision := range []string{"lane_raise", "waiver"} {
		t.Run(decision, func(t *testing.T) {
			t.Parallel()
			lane := "standard"
			if decision == "waiver" {
				lane = "assured"
			}
			m := newEpicPermitFixture(t, lane, "work.go", true, lane == "assured", true)
			ctx := context.Background()
			permit := m.permit(t)
			attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t))
			if err != nil {
				t.Fatal(err)
			}
			original := commandResultFields(t, m.f, "show", m.task)
			before := startEventCount(t, m.f.workspace)
			lower := m.f.run("--json", "issue", "update", m.task, "--lane", "routine", "--actor", "human:mark", "--idempotency-key", "late-lower")
			if lower.err == nil || !strings.Contains(lower.stderr, "lane-lowering-requires-waiver") || startEventCount(t, m.f.workspace) != before {
				t.Fatalf("sent task allowed direct lane lowering: %#v", lower)
			}
			if decision == "lane_raise" {
				lifecycleResult(t, m.f.run("--json", "issue", "update", m.task, "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "late-raise"), "issue.update")
				assertPreApprovalPermission(t, m.f, m.epic, m.request.Target.RunID, "paused")
			} else {
				waiveSuccess(t, waiveForTest(m.f, m.task, m.task+"\n", true, "--lane", "standard", "--idempotency-key", "late-waiver"))
			}
			shown := commandResultFields(t, m.f, "show", m.task)
			if !reflect.DeepEqual(shown["kept"], original["kept"]) || !reflect.DeepEqual(shown["epic_merge"], original["epic_merge"]) ||
				shown["issue"].(map[string]any)["status"] != "in_review" {
				t.Fatal("lane decision replaced the reservation or the sent permission")
			}
			m.mergedResponse(attempt)
			o, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
			if err != nil || !o.InEpic {
				t.Fatalf("lane decision lost already sent work: %+v, %v", o, err)
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			shown = commandResultFields(t, m.f, "show", m.task)
			receipt := shown["epic_merge"].(map[string]any)
			originalReceipt := original["epic_merge"].(map[string]any)
			if !reflect.DeepEqual(receipt["attempt"], originalReceipt["attempt"]) || shown["kept"] != nil || shown["completion"] != nil ||
				shown["issue"].(map[string]any)["status"] != "in_epic" {
				t.Fatal("lane decision changed the merge attribution or prevented the task entering the epic")
			}
			before = startEventCount(t, m.f.workspace)
			refused := waiveForTest(m.f, m.task, m.task+"\n", true, "--lane", "routine", "--idempotency-key", "after-merge-waiver")
			if refused.err == nil || !strings.Contains(refused.stderr, "waiver-not-in-review") || startEventCount(t, m.f.workspace) != before {
				t.Fatalf("waiver after counted merge: %#v", refused)
			}
		})
	}
}
