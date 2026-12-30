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
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/persondecision"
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
