//go:build fid_epic_rehearsal

package main

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/persondecision"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalEpicTaskMergeTakeover(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"pending", "mismatched", "closed"} {
		t.Run(outcome, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			other := m.f.createTask("Unrelated task")
			takeover, claim, unrelated, insert := replacementEvents(t, m, other)
			events := []journal.Event{takeover, claim, unrelated}
			for _, e := range events {
				if err := epicDryRun(t, m, e); err != nil {
					t.Fatalf("replacement before attempt should be admissible: %s: %v", e.EventType, err)
				}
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
					t.Fatalf("expected uncounted observation: %+v, %v", observed, err)
				}
			}
			if outcome == "closed" {
				for _, e := range events {
					if err := epicDryRun(t, m, e); err != nil {
						t.Fatalf("closed unmerged attempt blocked %s: %v", e.EventType, err)
					}
				}
				taken, _ := lifecycleResult(t, m.f.run(takeoverArgs(m.task)...), "task.takeover")
				if taken["previous_hold_id"] != takeover.Effects[0].PK["id"] {
					t.Fatalf("takeover did not replace its review reservation: %v", taken)
				}
				if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
					t.Fatalf("rebuild: %#v", rebuilt)
				}
				shown := commandResultFields(t, m.f, "show", m.task)
				working, ok := shown["working"].(map[string]any)
				if !ok || working["hold_id"] != taken["hold_id"] || working["actor"] != "human:mark" ||
					shown["kept"] != nil || shown["issue"].(map[string]any)["status"] != "in_review" {
					t.Fatal("confirmed unmerged closure did not preserve the permitted replacement after rebuild")
				}
				return
			}
			events = append(events, insert)
			assertEpicReplacementRefused(t, m, events, attempt.ID)
			if t.Failed() {
				return
			}
			if outcome == "pending" {
				observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
				if err != nil || !observed.InEpic {
					t.Fatalf("replacement interfered with observation: %+v, %v", observed, err)
				}
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			if outcome == "pending" {
				assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
			} else {
				assertEpicReplacementRefused(t, m, events, attempt.ID)
			}
		})
	}
}

func takeoverArgs(task string) []string {
	return []string{"--json", "takeover", task, "--actor", "human:mark", "--reason", "Inspect sent work"}
}

func epicDryRun(t *testing.T, m *epicPermitFixture, e journal.Event) error {
	t.Helper()
	conn, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, conn)
	return journal.DryRunProjectEvent(conn, e)
}

func replacementEvents(t *testing.T, m *epicPermitFixture, other string) (takeover, claim, unrelated, insert journal.Event) {
	t.Helper()
	conn, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, conn)
	at := m.f.clock().UTC().Truncate(time.Second)
	var previous string
	if err := conn.QueryRow("SELECT hold_id FROM handoffs WHERE id=?", m.request.HandoffID).Scan(&previous); err != nil {
		t.Fatal(err)
	}
	hold, err := holds.CurrentByID(conn, previous)
	if err != nil {
		t.Fatal(err)
	}
	_, decision, err := persondecision.Effect(conn, "takeover", "human:mark", "task", m.task, "Inspect sent work", at)
	if err != nil {
		t.Fatal(err)
	}
	replacement := holds.New("HLD-dry-run", m.task, project.WorktreeID(m.f.workspace), m.f.workspace, "human:mark", at, &previous)
	takeover = journal.Event{EventSchema: journal.EventSchemaV2, EventType: "task.taken-over", CommandName: "task.takeover", OccurredAt: at,
		ActorV2:   journal.EventActor{ActorType: "human", ActorID: "mark", Producer: "fid-standalone", ProvenanceRef: "test"},
		Aggregate: journal.Aggregate{ID: m.task, Type: "task", Sequence: 1}, Effects: []journal.Effect{hold.Release("takeover", at), decision, replacement.Insert()}}
	replacement.Actor = "agent:builder"
	claim = journal.Event{EventSchema: journal.EventSchemaV2, EventType: "hold.taken", CommandName: "next.claim", OccurredAt: at,
		ActorV2:   journal.EventActor{ActorType: "agent", ActorID: "builder", Producer: "fid-standalone", ProvenanceRef: "test"},
		Aggregate: journal.Aggregate{ID: replacement.ID, Type: "hold", Sequence: 1}, Effects: []journal.Effect{hold.Release("replaced", at), replacement.Insert()}}
	// A journal Event can also try to release the reservation for a task
	// other than the one it claims, bypassing a guard on the new task alone.
	replacement.TaskID, replacement.Replaces = other, nil
	unrelated = claim
	unrelated.Effects = []journal.Effect{hold.Release("replaced", at), replacement.Insert()}
	// An insert alone cannot replace an open hold. Require the attempt's
	// diagnostic even if the unique index would independently refuse it.
	insert = claim
	insert.Effects = claim.Effects[1:]
	return
}

func assertEpicReplacementRefused(t *testing.T, m *epicPermitFixture, events []journal.Event, attempt string) {
	t.Helper()
	before := startEventCount(t, m.f.workspace)
	shown := commandResultFields(t, m.f, "show", m.task)
	for i, event := range events {
		if err := epicDryRun(t, m, event); err == nil || !strings.Contains(err.Error(), attempt) {
			t.Errorf("journal admitted replacement or refused for the wrong reason (%d, %s): %v", i, event.EventType, err)
		}
	}
	got := m.f.run(takeoverArgs(m.task)...)
	if got.err == nil || !strings.Contains(got.stderr, attempt) {
		t.Errorf("takeover accepted or refused for the wrong reason: %#v", got)
	}
	assertJSONFailureCode(t, got.stderr, "task.takeover", "transition-not-permitted")
	after := commandResultFields(t, m.f, "show", m.task)
	if startEventCount(t, m.f.workspace) != before || shown["kept"] == nil || !reflect.DeepEqual(after["kept"], shown["kept"]) ||
		!reflect.DeepEqual(after["issue"], shown["issue"]) || !reflect.DeepEqual(after["epic_merge"], shown["epic_merge"]) {
		t.Error("replacement changed the event count, task, reservation or merge receipt")
	}
}

// A changed reservation is now refused at admission. Keep the observation's
// independent reservation check covered using a deliberately altered copy of
// the temporary projection, without appending an impossible history.
func TestPreApprovalRehearsalEpicTaskMergeChangedReservation(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	attempt, err := mergework.RecordEpicMergeAttempt(context.Background(), m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, conn)
	tx, err := conn.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var previous string
	if err := tx.QueryRow("SELECT hold_id FROM handoffs WHERE id=?", m.request.HandoffID).Scan(&previous); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("UPDATE holds SET kept=0 WHERE id=?", previous); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO holds(id,task_id,worktree_id,worktree_root,actor,since,expires_at,replaces_hold_id,last_heartbeat_at,kept)
 SELECT 'HLD-replacement',task_id,worktree_id,worktree_root,'human:mark',since,expires_at,id,last_heartbeat_at,0 FROM holds WHERE id=?`, previous); err != nil {
		t.Fatal(err)
	}
	permit := attempt.Permit
	o := epicmerge.Observation{ID: "EMO-dry-run", AttemptID: attempt.ID, Actor: "agent:loop", At: attempt.At, PR: permit.Request.PR,
		Repository: permit.Repository, State: "MERGED", Branch: permit.Request.Target.Branch, Head: permit.Request.Head,
		Commit:    github.CommitFacts{SHA: practiceMergedCommit, Tree: permit.Tree, Parents: []string{permit.Request.Base, permit.Request.Head}},
		TargetTip: practiceMergedCommit, MergedAt: attempt.At}
	if effects, err := journal.EpicMergeObservationEffects(tx, attempt, &o); err != nil || o.InEpic || len(effects) != 1 {
		t.Fatalf("observation would release a changed reservation: %+v, %v", o, err)
	}
}

func TestPreApprovalRehearsalEpicTaskMergeMissingWorktree(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"pending", "mismatched", "closed"} {
		t.Run(outcome, func(t *testing.T) {
			t.Parallel()
			var main string
			m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, func(f *statusFixture, _, _ string) {
				main = f.workspace
				f.workspace = gittest.AddWorktree(t, main)
			})
			attempt, err := mergework.RecordEpicMergeAttempt(context.Background(), m.options, m.permit(t), m.runner(t))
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
				o, err := mergework.ObserveEpicMerge(context.Background(), m.options, attempt.ID, m.runner(t))
				if err == nil || o.ID == "" || o.InEpic {
					t.Fatalf("expected uncounted observation: %+v, %v", o, err)
				}
			}
			// The builder's linked worktree disappears, but the shared Git
			// directory, ledger and hand-off objects are still accessible.
			if err := os.RemoveAll(m.f.workspace); err != nil {
				t.Fatal(err)
			}
			m.f.workspace = main
			board := commandResultFields(t, m.f, "status")
			for _, raw := range board["needs_you"].([]any) {
				item := raw.(map[string]any)
				if item["kind"] != "worktree-missing" {
					continue
				}
				if item["subject"].(map[string]any)["id"] != m.task {
					continue
				}
				action := item["next_action"].(string)
				summary := item["summary"].(string)
				if outcome == "closed" {
					if !strings.Contains(action, "fid takeover "+m.task) {
						t.Fatalf("confirmed unmerged closure lost takeover advice: %v", item)
					}
				} else if strings.Contains(action, "fid takeover") || !strings.Contains(summary, attempt.ID) || !strings.Contains(action, "fid show "+m.task) {
					t.Fatalf("status offered takeover before reconciling the sent merge: %v", item)
				}
				return
			}
			t.Fatal("missing review worktree not reported")
		})
	}
}
