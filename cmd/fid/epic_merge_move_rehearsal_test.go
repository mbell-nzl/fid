//go:build fid_epic_rehearsal

package main

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalEpicTaskMergeMovedPending(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"pending", "mismatched", "closed"} {
		t.Run(outcome, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			other, _ := lifecycleResult(t, m.f.run("--json", "issue", "create", "--kind", "epic", "--title", "Other epic", "--scheduling", "sequential", "--actor", "human:mark", "--idempotency-key", "other-epic"), "issue.create")
			id := other["issue"].(map[string]any)["id"].(string)
			lifecycleResult(t, m.f.run("--json", "epic", "validation", "add", id, "--claim", "Other work", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "other-validation"), "epic.validation.add")
			event := pendingMoveEvent(t, m, id)
			if err := epicDryRun(t, m, event); err != nil {
				t.Fatalf("move before attempt should be admissible: %v", err)
			}
			ctx := context.Background()
			attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
			if err != nil {
				t.Fatal(err)
			}
			if outcome == "pending" {
				assertPendingMoveRefused(t, m, event, id, attempt.ID)
				if t.Failed() {
					return
				}
			}
			lifecycleResult(t, m.f.run("--json", "epic", "withdraw", m.epic, "--actor", "human:mark", "--reason", "Stop during send"), "epic.withdraw")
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
					t.Fatalf("expected uncounted outcome: %+v, %v", observed, err)
				}
			}
			if outcome == "closed" {
				if err := epicDryRun(t, m, event); err != nil {
					t.Fatalf("confirmed unmerged closure blocked move admission: %v", err)
				}
				lifecycleResult(t, m.f.run(pendingMoveArgs(m.task, id)...), "issue.move")
				shown := commandResultFields(t, m.f, "show", m.task)
				if shown["issue"].(map[string]any)["parent_id"] != id {
					t.Fatalf("closed unmerged attempt blocked move: %v", shown)
				}
				return
			}
			assertPendingMoveRefused(t, m, event, id, attempt.ID)
			if t.Failed() {
				return
			}
			assertMergeRestartRefused(t, m, attempt.ID)
			if outcome == "pending" {
				observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
				if err != nil || !observed.InEpic {
					t.Fatalf("move interfered with observation: %+v, %v", observed, err)
				}
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			if outcome == "pending" {
				assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
			} else {
				assertPendingMoveRefused(t, m, event, id, attempt.ID)
			}
		})
	}
}

func pendingMoveArgs(task, target string) []string {
	return []string{"--json", "issue", "move", task, "--epic", target, "--sequence", "1", "--actor", "human:mark", "--reason", "Move sent work"}
}

func pendingMoveEvent(t *testing.T, m *epicPermitFixture, target string) journal.Event {
	t.Helper()
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, q)
	sequence := 1
	state, err := journal.ResolveIssueMove(q, m.task, target, "human:mark", "Move sent work", &sequence, nil)
	if err != nil {
		t.Fatal(err)
	}
	at := m.f.clock().UTC().Truncate(time.Second)
	stamp := at.Format(time.RFC3339)
	prior := map[string]any{"parent_id": state.FromEpic, "sequence": *state.PriorSequence, "updated_at": state.UpdatedAt}
	event := journal.Event{EventID: "EVT-dry-run", EventSchema: journal.EventSchemaV2, EventType: "issue.moved", CommandName: "issue.move", OccurredAt: at,
		ActorV2:   journal.EventActor{ActorType: "human", ActorID: "mark", Producer: "fid-standalone", ProvenanceRef: "test"},
		Aggregate: journal.Aggregate{ID: m.task, Type: "issue", Sequence: 1}, Effects: []journal.Effect{{Op: "update", Table: "issues", PK: map[string]any{"id": m.task},
			Values: map[string]any{"parent_id": target, "sequence": sequence, "updated_at": stamp}, Prior: prior, Preconditions: prior}}}
	revisions, err := issues.BuildIssueRevisionEffects([]issues.IssueRevision{{IssueID: m.task, Observed: state.Revision}})
	if err != nil {
		t.Fatal(err)
	}
	event.Effects = append(event.Effects, revisions...)
	event.Effects = append(event.Effects, journal.Effect{Op: "activity", Table: "activity_log", PK: map[string]any{"id": "ACT-dry-run"},
		Values: map[string]any{"journal_event_id": event.EventID, "ref_type": "issue", "ref_id": m.task, "event": "issue-moved",
			"details": mergeAdmissionJSON(t, state.IssueMove), "actor": "human:mark", "occurred_at": stamp}})
	return event
}

func assertPendingMoveRefused(t *testing.T, m *epicPermitFixture, event journal.Event, target, attempt string) {
	t.Helper()
	before := startEventCount(t, m.f.workspace)
	shown := commandResultFields(t, m.f, "show", m.task)
	if err := epicDryRun(t, m, event); err == nil || !strings.Contains(err.Error(), attempt) {
		t.Errorf("journal admitted move while merge needs reconciliation: %v", err)
	}
	got := m.f.run(pendingMoveArgs(m.task, target)...)
	if got.err == nil || !strings.Contains(got.stderr, attempt) {
		t.Errorf("move accepted or refused for the wrong reason: %#v", got)
	}
	after := commandResultFields(t, m.f, "show", m.task)
	if startEventCount(t, m.f.workspace) != before || shown["kept"] == nil || !reflect.DeepEqual(after["kept"], shown["kept"]) ||
		!reflect.DeepEqual(after["issue"], shown["issue"]) || !reflect.DeepEqual(after["epic_merge"], shown["epic_merge"]) {
		t.Error("move changed the event count, task, reservation or merge receipt")
	}
}
