//go:build fid_epic_rehearsal

package main

import (
	"context"
	"database/sql"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/persondecision"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalEpicTaskMergeCancellation(t *testing.T) {
	t.Parallel()
	var outside string
	m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, func(f *statusFixture, _, task string) {
		outside = f.createTask("Outside work")
		linkPlanBlocker(t, f, task, outside)
	})
	conn, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	cancel := cancellationEvent(t, m, conn)
	if err := journal.DryRunProjectEvent(conn, cancel); err != nil {
		t.Fatalf("cancellation before merge attempt should be admissible: %v", err)
	}

	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	m.mergedResponse(attempt)
	before := startEventCount(t, m.f.workspace)
	t.Run("journal admission", func(t *testing.T) {
		if err := journal.DryRunProjectEvent(conn, cancel); err == nil || !strings.Contains(err.Error(), attempt.ID) {
			t.Fatalf("pending merge allowed cancellation in journal: %v", err)
		}
	})
	assertEpicMergeCancellationRefused(t, m, attempt.ID)
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("refused cancellation wrote an event")
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
	assertOutsideMergeDependency(t, m, outside)

	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic {
		t.Fatalf("cancellation interfered with observation: %+v, %v", observed, err)
	}
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
	assertOutsideMergeDependency(t, m, outside)
}

func cancellationEvent(t *testing.T, m *epicPermitFixture, conn *sql.DB) journal.Event {
	t.Helper()
	at := m.f.clock().UTC().Truncate(time.Second)
	stamp := at.Format(time.RFC3339)
	var revision int
	if err := conn.QueryRow("SELECT revision FROM issues WHERE id=?", m.task).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	event := journal.Event{EventID: "EVT-dry-run", EventSchema: journal.EventSchemaV2, EventType: "issue.transitioned", CommandName: "issue.transition", OccurredAt: at,
		ActorV2:   journal.EventActor{ActorType: "human", ActorID: "mark", Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"},
		Aggregate: journal.Aggregate{Type: "issue", ID: m.task, Sequence: 1},
		Effects: []journal.Effect{{Op: "update", Table: "issues", PK: map[string]any{"id": m.task},
			Values: map[string]any{"status": "cancelled", "updated_at": stamp}, Prior: map[string]any{"status": "in_review"},
			Preconditions: map[string]any{"status": "in_review", "workflow_id": "task-default"}}}}
	revisions, err := issues.BuildIssueRevisionEffects([]issues.IssueRevision{{IssueID: m.task, Observed: revision}})
	if err != nil {
		t.Fatal(err)
	}
	release, err := holds.EndForTask(conn, m.task, "cancelled", at)
	if err != nil {
		t.Fatal(err)
	}
	_, decision, err := persondecision.Effect(conn, "cancel", "human:mark", "task", m.task, "Try cancelling sent work", at)
	if err != nil {
		t.Fatal(err)
	}
	event.Effects = append(event.Effects, revisions...)
	event.Effects = append(event.Effects, release...)
	event.Effects = append(event.Effects, decision, journal.Effect{Op: "activity", Table: "activity_log", PK: map[string]any{"id": "ACT-dry-run"},
		Values: map[string]any{"journal_event_id": event.EventID, "ref_type": "issue", "ref_id": m.task, "event": "status-changed",
			"details": map[string]any{"from": "in_review", "to": "cancelled"}, "actor": "mark", "occurred_at": stamp}})
	return event
}

func assertEpicMergeCancellationRefused(t *testing.T, m *epicPermitFixture, attempt string) {
	t.Helper()
	refused := m.f.run("--json", "issue", "transition", m.task, "--to", "cancelled", "--actor", "human:mark", "--reason", "Try cancelling sent work")
	if refused.err == nil || !strings.Contains(refused.stderr, attempt) || !strings.Contains(refused.stderr, "reconcile") || !strings.Contains(refused.stderr, "epic-merge-unreconciled") {
		t.Fatalf("cancellation while merge needs reconciliation: %#v", refused)
	}
	assertJSONFailureCode(t, refused.stderr, "issue.transition", "transition-not-permitted")
}

func assertOutsideMergeDependency(t *testing.T, m *epicPermitFixture, outside string) {
	t.Helper()
	result, _ := lifecycleResult(t, m.f.run("--json", "next"), "next.get")
	for _, raw := range result["queue"].([]any) {
		row := raw.(map[string]any)
		if row["id"] == outside {
			if row["reason"] != "blocked" || !reflect.DeepEqual(row["blocked_by"], []any{m.task}) {
				t.Fatalf("outside dependency released: %v", row)
			}
			return
		}
	}
	t.Fatal("outside dependent disappeared from queue")
}

func TestPreApprovalRehearsalEpicTaskMergeTakeover(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	taken, _ := lifecycleResult(t, m.f.run("--json", "takeover", m.task, "--actor", "human:mark", "--reason", "Inspect the task while the merge is pending"), "task.takeover")
	replacement := taken["hold_id"].(string)
	if replacement == taken["previous_hold_id"] || taken["previous_hold_id"] == nil {
		t.Fatalf("takeover did not replace the hand-off reservation: %v", taken)
	}
	m.mergedResponse(attempt)
	before := startEventCount(t, m.f.workspace)
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err == nil || observed.ID == "" || observed.InEpic || observed.Commit.SHA != practiceMergedCommit || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("takeover must leave a durable uncounted merge observation: %+v, %v", observed, err)
	}
	assertReplacementReservation(t, m, replacement, observed.ID)
	assertEpicMergeCancellationRefused(t, m, attempt.ID)
	retry, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err == nil || !reflect.DeepEqual(retry, observed) || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("observation retry changed the taken-over work: %+v, %v", retry, err)
	}
	assertReplacementReservation(t, m, replacement, observed.ID)
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild takeover: %#v", rebuilt)
	}
	assertReplacementReservation(t, m, replacement, observed.ID)
}

func assertReplacementReservation(t *testing.T, m *epicPermitFixture, hold, observation string) {
	t.Helper()
	assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", m.task), "issue.show")
	working, ok := shown["working"].(map[string]any)
	if !ok || working["hold_id"] != hold || working["actor"] != "human:mark" {
		t.Fatalf("observation changed replacement hold: %v", shown)
	}
	if shown["kept"] != nil || working["lapsed"] != false {
		t.Fatalf("observation changed live replacement reservation: %v", shown)
	}
	receipt := shown["epic_merge"].(map[string]any)["observation"].(map[string]any)
	if receipt["id"] != observation || receipt["in_epic"] != false {
		t.Fatalf("uncounted observation missing from receipt: %v", receipt)
	}
}

func TestPreApprovalRehearsalEpicTaskMergeCIReturn(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"pending", "mismatched", "closed"} {
		t.Run(outcome, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			const link = "https://github.com/example/practice/actions/runs/123/job/456"
			failure := mergerecord.CIFailure{HandoffID: m.request.HandoffID, Head: m.request.Head, Check: "quality", RunID: 123, Attempt: 1, URL: link}
			original := commandResultFields(t, m.f, "show", m.task)
			args := ciFailureArgs(m.task, original["handoff"].(map[string]any), "agent:loop", "quality", "1", link)
			if err := dryRunEpicCIReturn(t, m, failure); err != nil {
				t.Fatalf("CI return before merge attempt should be admissible: %v", err)
			}
			ctx := context.Background()
			attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
			if err != nil {
				t.Fatal(err)
			}
			if outcome == "closed" {
				m.remote["pr"].(map[string]any)["state"] = "CLOSED"
			} else {
				m.mergedResponse(attempt)
				if outcome == "mismatched" {
					m.remote["pr"].(map[string]any)["baseRefName"] = "trunk"
				}
			}
			if outcome != "pending" {
				observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
				if err == nil || observed.ID == "" || observed.InEpic {
					t.Fatalf("expected a durable uncounted outcome: %+v, %v", observed, err)
				}
			}
			if outcome == "closed" {
				if err := dryRunEpicCIReturn(t, m, failure); err != nil {
					t.Fatalf("closed unmerged attempt blocked journal CI return: %v", err)
				}
				result, _ := lifecycleResult(t, m.f.run(args...), "rework.ci-failure")
				if result["returned"] != true {
					t.Fatalf("closed unmerged attempt blocked CI return: %v", result)
				}
				return
			}
			assertEpicCIReturnRefused(t, m, failure, args, attempt.ID, original["kept"])
			if t.Failed() {
				return
			}
			if outcome == "pending" {
				observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
				if err != nil || !observed.InEpic {
					t.Fatalf("delayed CI return interfered with observation: %+v, %v", observed, err)
				}
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			if outcome == "pending" {
				assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
				assertCIReturnRefused(t, m.f, args, "transition-not-permitted", attempt.ID)
			} else {
				assertEpicCIReturnRefused(t, m, failure, args, attempt.ID, original["kept"])
			}
		})
	}
}

// Build the delayed return as a complete Event for the shared admission path.
func dryRunEpicCIReturn(t *testing.T, m *epicPermitFixture, failure mergerecord.CIFailure) error {
	t.Helper()
	conn, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, conn)
	h, err := reviewrecord.LatestHandoff(conn, m.task)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := policy.Load(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	now := m.f.clock().UTC().Truncate(time.Second)
	record := mergerecord.CIReturn{CIFailure: failure, ID: "CFR-abcdef", TaskID: m.task, Actor: "agent:loop", At: now.Format(time.RFC3339), Policy: loaded.Effective, Source: loaded.Source}
	effects, err := journal.CIReturnEffects(conn, h.HoldID, record, now)
	if err != nil {
		t.Fatal(err)
	}
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "task.ci-failed", CommandName: "rework.ci-failure", OccurredAt: now,
		ActorV2:   journal.EventActor{ActorType: "agent", ActorID: "loop", Producer: "fid-standalone", ProvenanceRef: "test"},
		Aggregate: journal.Aggregate{ID: record.ID, Type: "ci-rework", Sequence: 1}, Effects: effects}
	return journal.DryRunProjectEvent(conn, event)
}

func assertEpicCIReturnRefused(t *testing.T, m *epicPermitFixture, failure mergerecord.CIFailure, args []string, attempt string, kept any) {
	t.Helper()
	before := startEventCount(t, m.f.workspace)
	original := commandResultFields(t, m.f, "show", m.task)
	t.Run("journal", func(t *testing.T) {
		if err := dryRunEpicCIReturn(t, m, failure); err == nil || !strings.Contains(err.Error(), attempt) {
			t.Fatalf("journal CI return while merge needs reconciliation: %v", err)
		}
	})
	t.Run("command", func(t *testing.T) {
		got := m.f.run(args...)
		if got.err == nil {
			t.Fatalf("CI return accepted after epic merge attempt: %s", got.stdout)
		}
		assertJSONFailureCode(t, got.stderr, "rework.ci-failure", "transition-not-permitted")
		if !strings.Contains(got.stderr, attempt) {
			t.Fatalf("CI return refusal did not name the attempt: %#v", got)
		}
	})
	shown := commandResultFields(t, m.f, "show", m.task)
	if startEventCount(t, m.f.workspace) != before || shown["issue"].(map[string]any)["status"] != "in_review" ||
		kept == nil || !reflect.DeepEqual(shown["kept"], kept) || !reflect.DeepEqual(shown["epic_merge"], original["epic_merge"]) {
		t.Errorf("delayed CI return changed the journal, state or reservation: state=%v kept=%v", shown["issue"].(map[string]any)["status"], shown["kept"])
	}
}
