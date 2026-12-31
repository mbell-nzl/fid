//go:build fid_epic_rehearsal

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalEpicTaskMergeLateReview(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"pending", "mismatched", "closed"} {
		t.Run(outcome, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			input := changesInput("primary")
			event := lateReviewEvent(t, m, input)
			if err := epicDryRun(t, m, event); err != nil {
				t.Fatalf("review before attempt should be admissible: %v", err)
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
					t.Fatalf("expected uncounted outcome: %+v, %v", observed, err)
				}
			}
			if outcome == "closed" {
				if err := epicDryRun(t, m, event); err != nil {
					t.Fatalf("closed unmerged attempt blocked review admission: %v", err)
				}
				lifecycleResult(t, recordReviewTask(t, m.f, input, "late-review", "agent:reviewer", m.task), "review.record")
				if state, _ := taskState(t, m.f, m.task); state != "in_progress" {
					t.Fatalf("closed unmerged attempt prevented review return: %s", state)
				}
				return
			}
			assertLateReviewRefused(t, m, event, input, attempt.ID)
			if t.Failed() {
				return
			}
			if outcome == "pending" {
				observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
				if err != nil || !observed.InEpic {
					t.Fatalf("late review interfered with observation: %+v, %v", observed, err)
				}
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			if outcome == "pending" {
				assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
			} else {
				withdrawTestRun(t, m.f, m.epic)
				assertLateReviewRefused(t, m, event, input, attempt.ID)
			}
		})
	}
}

// Build a complete CHANGES Event before the attempt so its later admission
// tests a delayed, otherwise valid review with the exact hand-off reservation.
func lateReviewEvent(t *testing.T, m *epicPermitFixture, input map[string]any) journal.Event {
	t.Helper()
	var in reviewrecord.Input
	if err := json.Unmarshal([]byte(mergeAdmissionJSON(t, input)), &in); err != nil {
		t.Fatal(err)
	}
	conn, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, conn)
	fp, err := fingerprint.Compute(m.f.workspace, m.request.Base, m.request.Head)
	if err != nil {
		t.Fatal(err)
	}
	at := m.f.clock().UTC().Truncate(time.Second)
	round := reviewrecord.Round{ID: "RND-dry-run", TaskID: m.task, HandoffID: m.request.HandoffID,
		Reviewer: in.Reviewer, Stream: in.Stream, Profiles: in.Profiles, Verdict: in.Verdict, Purpose: in.Purpose, Verification: in.Verification, Provenance: in.Provenance,
		RecordedBy: "agent:reviewer", At: at.Format(time.RFC3339), Binding: reviewrecord.Bind(fp),
		Findings: []reviewrecord.Finding{}}
	for i, f := range in.Findings {
		round.Findings = append(round.Findings, reviewrecord.Finding{ID: fmt.Sprintf("RND-dry-run-%d", i+1), FindingInput: f})
	}
	effects, err := reviewwork.Effects(round)
	if err != nil {
		t.Fatal(err)
	}
	rework, err := journal.ReviewReworkEffects(conn, round)
	if err != nil {
		t.Fatal(err)
	}
	event := journal.Event{EventID: "EVT-dry-run", EventSchema: journal.EventSchemaV2, EventType: "review.round-recorded", CommandName: "review.record",
		OccurredAt: at, ActorV2: journal.EventActor{ActorType: "agent", ActorID: "reviewer", Producer: "fid-standalone", ProvenanceRef: "test"},
		Aggregate: journal.Aggregate{ID: round.ID, Type: "review", Sequence: 1}, Effects: append(effects, rework...)}
	digest := strings.Repeat("a", 64)
	event.Idempotency = &journal.EventIdempotency{Key: "late-review", RequestDigest: digest, Scope: "review.record:project"}
	event.Effects = append(event.Effects, journal.Effect{Op: "insert", Table: "idempotency_results",
		PK: map[string]any{"operation_scope": event.Idempotency.Scope, "idempotency_key": event.Idempotency.Key},
		Values: map[string]any{"request_digest": digest, "request_field_digests_json": "{}", "result_entity_id": round.ID,
			"result_event_id": event.EventID, "aggregate_sequence": 1, "result_json": mergeAdmissionJSON(t, reviewwork.Result{Round: round, At: round.At}), "created_at": round.At}})
	return event
}

func assertLateReviewRefused(t *testing.T, m *epicPermitFixture, event journal.Event, input map[string]any, attempt string) {
	t.Helper()
	before := startEventCount(t, m.f.workspace)
	shown := commandResultFields(t, m.f, "show", m.task)
	if err := epicDryRun(t, m, event); err == nil || !strings.Contains(err.Error(), attempt) {
		t.Errorf("journal admitted delayed CHANGES: %v", err)
	}
	got := recordReviewTask(t, m.f, input, "late-review", "agent:reviewer", m.task)
	if got.err == nil || !strings.Contains(got.stderr, attempt) {
		t.Errorf("delayed CHANGES accepted or refused for the wrong reason: %#v", got)
	}
	after := commandResultFields(t, m.f, "show", m.task)
	if startEventCount(t, m.f.workspace) != before || shown["kept"] == nil || !reflect.DeepEqual(after["kept"], shown["kept"]) ||
		!reflect.DeepEqual(after["issue"], shown["issue"]) || !reflect.DeepEqual(after["epic_merge"], shown["epic_merge"]) {
		t.Error("delayed review changed the event count, task, reservation or merge receipt")
	}
}
