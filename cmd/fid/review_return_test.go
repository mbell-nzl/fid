package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/holds"

	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestReviewReturnAdmissionAndInterruptedClaim(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, denial string
	}{
		{"changed-fingerprint", "fingerprint differs"},
		{"fresh-evidence", "no complete fresh answers"},
		{"wrong-round", "name an earlier round"},
		{"wrong-revision", "Effects differ"},
		{"valid", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, task := canonicalReviewFixture(t)
			fields, _ := lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "changes", "human:courier", task), "review.record")
			round := fields["round"].(map[string]any)
			if tc.name == "fresh-evidence" {
				id := round["findings"].([]any)[0].(map[string]any)["id"].(string)
				lifecycleResult(t, f.run("--json", "finding", "answer", id, "--actor", "agent:builder", "--text", "The focused test passed."), "finding.answer")
			}
			prepareSecondReviewHandoff(t, f, task)
			if tc.name == "changed-fingerprint" {
				writeBackupTestFile(t, filepath.Join(f.workspace, "notes.md"), "Changed after review\n")
				runGitForTest(t, f.workspace, "add", ".")
				runGitForTest(t, f.workspace, "commit", "-m", "Changed after review")
			}
			reviewHandoffTask(t, f, "second-handoff", task)
			conn, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer closeCommandDB(t, conn)
			h, err := reviewrecord.LatestHandoff(conn, task)
			if err != nil {
				t.Fatal(err)
			}
			id := round["id"].(string)
			if tc.name == "wrong-round" {
				id = "RND-ffffff"
			}
			event, err := journal.ReviewReturnEvent(conn, h, id, "agent:builder", f.clock())
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "wrong-revision" {
				event.Effects[0].Values["revision"] = 999
			}
			before := readAllPolicyJournal(t, f.workspace)
			err = journal.WithLock(f.workspace, journal.LockOwner{Command: "review return test"}, func(lock *journal.WriteLock) error {
				_, err := journal.CommitEvent(lock, conn, event)
				return err
			})
			if tc.denial != "" {
				if err == nil || !strings.Contains(err.Error(), tc.denial) || readAllPolicyJournal(t, f.workspace) != before {
					t.Fatalf("malformed return changed the journal or was refused for the wrong cause: %v", err)
				}
				if state, _ := taskState(t, f, task); state != "in_review" {
					t.Fatalf("refused return changed task to %s", state)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			// The process stopped after the return event, before taking the
			// linked hold. Replay must recover that exact kept work.
			if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
				t.Fatal(err)
			}
			got := selectionNext(t, f, "agent:builder")
			if got["kind"] != "rework" || got["task"].(map[string]any)["status"] != "in_progress" || got["hold"].(map[string]any)["replaces"] != h.HoldID {
				t.Fatalf("interrupted review return did not recover: %v", got)
			}
		})
	}
}

func TestReviewEvidenceMustFollowChangesRound(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, newAnswer string
		wantReview      bool
	}{
		{"rejected", "", false},
		{"repeated", "The focused test passed.", false},
		{"fresh", "The replay test also passed.", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// The answer and rejecting round have identical timestamps. Only
			// journal order can establish which evidence the reviewer saw.
			now := time.Now().UTC().Truncate(time.Second)
			f, task := canonicalReviewFixtureWithClock(t, "standard", false, func() time.Time { return now }, func(f *statusFixture) {
				trustedShowPolicy(t, f, func(raw string) string {
					return strings.Replace(raw, "[lanes.standard]", "[lanes.standard]\nrework_cap=3", 1)
				})
			})
			first, _ := lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "changes", "human:courier", task), "review.record")
			id := first["round"].(map[string]any)["findings"].([]any)[0].(map[string]any)["id"].(string)
			prepareSecondReviewHandoff(t, f, task)
			reviewHandoffTask(t, f, "second", task)
			answered, _ := lifecycleResult(t, f.run("--json", "finding", "answer", id, "--actor", "agent:builder", "--text", "The focused test passed."), "finding.answer")
			second := changesInput("primary")
			second["reviewer"].(map[string]any)["session_id"] = "second-review"
			second["findings"] = []any{}
			second["dispositions"] = []any{map[string]any{"finding_id": id, "disposition": "open", "reason": "The answer is insufficient"}}
			rejected, _ := lifecycleResult(t, recordReviewTask(t, f, second, "rejected", "human:courier", task), "review.record")
			if answered["response"].(map[string]any)["at"] != rejected["round"].(map[string]any)["at"] {
				t.Fatal("fixture must record the answer and round at the same time")
			}
			prepareSecondReviewHandoff(t, f, task)
			var newID string
			if tc.newAnswer != "" {
				answer, _ := lifecycleResult(t, f.run("--json", "finding", "answer", id, "--actor", "agent:builder", "--text", tc.newAnswer), "finding.answer")
				newID = answer["response"].(map[string]any)["id"].(string)
			}
			reviewHandoffTask(t, f, "third", task)
			if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
				t.Fatal(err)
			}
			listed, _ := lifecycleResult(t, f.run("--json", "review", "list", task), "review.list")
			finding := listed["rounds"].([]any)[0].(map[string]any)["findings"].([]any)[0].(map[string]any)
			after, _ := finding["answers_after_changes"].([]any)
			if newID == "" && len(after) != 0 || newID != "" && (len(after) != 1 || after[0] != newID) {
				t.Fatalf("review list identified the wrong answers after CHANGES: %v, new answer %s", after, newID)
			}
			builder, reviewer := f.workspace, gittest.AddWorktree(t, f.workspace)
			wantBuilder, wantReviewer := "rework", "none"
			if tc.wantReview {
				wantBuilder, wantReviewer = "none", "review"
			}
			if got := selectionNext(t, f, ""); got["kind"] != wantBuilder {
				t.Errorf("builder got %v, want %s", got["kind"], wantBuilder)
			}
			f.workspace = reviewer
			if got := selectionNext(t, f, ""); got["kind"] != wantReviewer {
				t.Errorf("reviewer got %v, want %s", got["kind"], wantReviewer)
			}
			actor, want := "agent:reviewer", "review"
			if !tc.wantReview {
				f.workspace, actor, want = builder, "agent:builder", "rework"
			}
			claimed := selectionNext(t, f, actor)
			if claimed["kind"] != want {
				t.Fatalf("claim got %v, want %s", claimed, want)
			}
			if _, err := journal.RebuildWorkspace(builder, fidmigrations.FS); err != nil {
				t.Fatal(err)
			}
			if got := selectionNext(t, f, actor); got["hold"] == nil || got["hold"].(map[string]any)["id"] != claimed["hold"].(map[string]any)["id"] {
				t.Fatalf("claim did not survive replay: %v", got)
			}
		})
	}
}

func TestUnchangedReviewRecoveryRespectsCap(t *testing.T) {
	t.Parallel()
	f, task := canonicalReviewFixtureWithClock(t, "standard", false, time.Now, func(f *statusFixture) {
		trustedShowPolicy(t, f, func(raw string) string {
			return strings.Replace(raw, "[lanes.standard]", "[lanes.standard]\nrework_cap=0", 1)
		})
	})
	lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "changes", "human:courier", task), "review.record")
	// A person may take over capped work and hand off the unchanged head.
	lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--reason", "Check the original change", "--idempotency-key", "take"), "task.takeover")
	reviewHandoffTask(t, f, "unchanged", task)
	got := selectionNext(t, f, "agent:builder")
	if got["kind"] != "none" || got["waiting"].(map[string]any)["kind"] != "rework-cap" {
		t.Fatalf("unchanged hand-off bypassed the cap: %v", got)
	}
	item := selectionItem(t, f, "rework-cap")
	if item == nil || !strings.Contains(item["summary"].(string), "1 rounds asked for changes; cap 0") {
		t.Fatalf("status omitted the capped recovery: %v", item)
	}
	lifecycleResult(t, f.run("--json", "rework", "allow", task, "--rounds", "1", "--actor", "human:mark", "--reason", "Allow the builder to fix it"), "task.rework-allow")
	got = selectionNext(t, f, "agent:builder")
	if got["kind"] != "rework" {
		t.Fatalf("allowance did not release the recovery: %v", got)
	}
}

// An old fid could reserve the separate stream after an unchanged primary
// CHANGES hand-off. Its already-started review must remain usable on rebuild.
func TestLegacyUnchangedReviewClaimContinues(t *testing.T) {
	t.Parallel()
	f, task := canonicalReviewFixtureWithLane(t, "assured")
	fields, _ := lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "changes", "human:courier", task), "review.record")
	round := fields["round"].(map[string]any)["id"].(string)
	prepareSecondReviewHandoff(t, f, task)
	reviewHandoffTask(t, f, "unchanged", task)
	builder, reviewer := f.workspace, gittest.AddWorktree(t, f.workspace)
	conn, err := reviewwork.OpenProjection(builder)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, conn)
	h, err := reviewrecord.LatestHandoff(conn, task)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := json.Marshal(h.JudgeBinding)
	if err != nil {
		t.Fatal(err)
	}
	now := f.clock().UTC().Truncate(time.Second)
	claim := "RCL-abcabc"
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "review.claimed", CommandName: "next.claim", OccurredAt: now,
		ActorV2:   journal.EventActor{ActorType: "agent", ActorID: "reviewer", Producer: "fid-standalone", ProvenanceRef: "test"},
		Aggregate: journal.Aggregate{ID: claim, Type: "review-claim", Sequence: 1},
		Effects: []journal.Effect{{Op: "insert", Table: "review_claims", PK: map[string]any{"id": claim}, Values: map[string]any{
			"task_id": task, "handoff_id": h.ID, "stream": "separate", "worktree_root": reviewer, "worktree_id": project.WorktreeID(reviewer),
			"actor": "agent:reviewer", "model": "claude/opus-5.5", "since": holds.Timestamp(now), "last_heartbeat_at": holds.Timestamp(now),
			"expires_at": holds.Timestamp(now.Add(time.Hour)), "ended_at": nil, "binding_json": string(binding),
		}}}}
	if err := journal.WithLock(builder, journal.LockOwner{Command: "legacy review claim test"}, func(lock *journal.WriteLock) error {
		_, err := journal.CommitEvent(lock, conn, event)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	before := readAllPolicyJournal(t, builder)
	returned, err := journal.ReviewReturnEvent(conn, h, round, "agent:builder", now)
	if err != nil {
		t.Fatal(err)
	}
	err = journal.WithLock(builder, journal.LockOwner{Command: "review return test"}, func(lock *journal.WriteLock) error {
		_, err := journal.CommitEvent(lock, conn, returned)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "no review or merge under way") || readAllPolicyJournal(t, builder) != before {
		t.Fatalf("return overtook a live review: %v", err)
	}
	if _, err := journal.RebuildWorkspace(builder, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
	got := selectionNext(t, f, "agent:builder")
	if got["kind"] != "none" || got["waiting"].(map[string]any)["kind"] != "review" {
		t.Fatalf("builder overtook a live review: %v", got)
	}
	f.workspace = reviewer
	got = selectionNext(t, f, "agent:reviewer")
	if got["kind"] != "review" || got["review"].(map[string]any)["stream"] != "separate" || got["hold"].(map[string]any)["id"] != claim {
		t.Fatalf("legacy review was lost on restart: %v", got)
	}
}
