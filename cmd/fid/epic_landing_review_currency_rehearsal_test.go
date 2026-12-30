//go:build fid_epic_rehearsal

package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func TestPreApprovalRehearsalLandingReviewPlanCurrency(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	approve := func() {
		t.Helper()
		approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
		if approved.err != nil {
			t.Fatalf("pre-approval: %#v", approved)
		}
	}
	approve()
	o := reviewRunOptions(f, epic)
	b := *readLandingEvidence(t, o).Binding
	judge := completeLandingReviews(t, o, b, "first")
	addPlanCriterion(t, f, task, "New requirement", 1)
	refuseCurrent := func(want string) {
		t.Helper()
		before := startEventCount(t, f.workspace)
		if _, err := epicwork.RecordLandingRollback(o, b, "Rollback for an outdated plan"); err == nil || !strings.Contains(err.Error(), want) || startEventCount(t, f.workspace) != before {
			t.Fatalf("outdated binding accepted: %v", err)
		}
	}
	refuseCurrent("paused")
	paused := readLandingEvidence(t, o)
	if paused.Complete || paused.Binding != nil || len(paused.Records) != 4 {
		t.Fatalf("paused plan still counted: %+v", paused)
	}
	approve()
	reapproved := readLandingEvidence(t, o)
	if reapproved.Complete || reapproved.Binding == nil || reapproved.Binding.Head != b.Head || reapproved.Binding.ApprovalID == b.ApprovalID {
		t.Fatalf("renewed approval inherited prior receipts: %+v", reapproved)
	}
	for _, receipt := range reapproved.Records {
		if receipt.Current {
			t.Fatalf("receipt from the previous approval counted: %+v", receipt)
		}
	}
	refuseCurrent("current approval")
	b = *reapproved.Binding
	newJudge := completeLandingReviews(t, o, b, "second")
	if newJudge.ID == judge.ID || !readLandingEvidence(t, o).Complete {
		t.Fatal("new approval failed to record its own evidence")
	}
	lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop the run"), "epic.withdraw")
	refuseCurrent("withdrawn")
	withdrawn := readLandingEvidence(t, o)
	if withdrawn.Complete || withdrawn.Binding != nil || len(withdrawn.Records) != 8 {
		t.Fatalf("withdrawn approval still counted: %+v", withdrawn)
	}
	approve()
	fresh := readLandingEvidence(t, o)
	if fresh.Complete || fresh.Binding == nil || fresh.Binding.RunID == b.RunID || fresh.Binding.Head != b.Head || len(fresh.Records) != 0 {
		t.Fatalf("new run inherited prior run receipts: %+v", fresh)
	}
	refuseCurrent("changed")
	b = *fresh.Binding
	before := startEventCount(t, f.workspace)
	for _, session := range []string{"first-primary", "second-primary", "second-separate", "second-judge"} {
		if _, err := epicwork.RecordLandingReview(o, b, landingReviewInput(epicreview.Primary, "agent:alias", session)); err == nil || !strings.Contains(err.Error(), "fresh session") || startEventCount(t, f.workspace) != before {
			t.Fatalf("new run admitted previous whole-epic review session %s: %v", session, err)
		}
	}
	completeLandingReviews(t, o, b, "third")
	if got := readLandingEvidence(t, o); !got.Complete || len(got.Records) != 4 {
		t.Fatalf("new run did not accept its own fresh evidence: %+v", got)
	}
}

// Resume a bound task without creating a second start receipt.
func landingReviewResumedBuilder(t *testing.T) (*statusFixture, string, string, string) {
	t.Helper()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approval: %#v", approved)
	}
	firstHold := reportStart(t, f, epic, task)
	lifecycleResult(t, f.run("--json", "park", "--hold", firstHold, "--actor", "agent:builder", "--interrupted", "--reason", "Interrupted", "--idempotency-key", "initial-park"), "hold.park")
	resumed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--epic", epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold := resumed["hold"].(map[string]any)
	if resumed["kind"] != "resume" || hold["replaces"] != firstHold {
		t.Fatalf("expected resumed task: %v", resumed)
	}
	resumeHold := hold["id"].(string)
	beforeStart := startEventCount(t, f.workspace)
	_, event := lifecycleResult(t, f.run("--json", "start", "--hold", resumeHold, "--actor", "agent:builder", "--idempotency-key", "resumed-session-start"), "task.start")
	if event != nil || startEventCount(t, f.workspace) != beforeStart {
		t.Fatalf("already bound resume unexpectedly wrote a start event: %v", event)
	}
	reportCommit(t, f, "notes.md")
	return f, epic, task, resumeHold
}

func TestPreApprovalRehearsalLandingReviewResumedBuilderSession(t *testing.T) {
	t.Parallel()
	f, epic, task, resumeHold := landingReviewResumedBuilder(t)
	// The session stops before checks or hand-off; only its usage key names it.
	output := filepath.Join(t.TempDir(), "agent.stdout")
	writeBackupTestFile(t, output, `{"type":"turn.completed","usage":{"input_tokens":20,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":5,"reasoning_output_tokens":0}}`)
	usage, _ := lifecycleResult(t, f.run("--json", "usage", "record", "--hold", resumeHold, "--actor", "agent:builder", "--tool", "codex", "--tool-output", output, "--idempotency-key", "resumed-session-usage"), "usage.record")
	record := usage["usage"].(map[string]any)
	if record["task_id"] != task || record["hold_id"] != resumeHold || record["role"] != "build" {
		t.Fatalf("usage did not identify the resumed builder: %v", record)
	}
	lifecycleResult(t, f.run("--json", "park", "--hold", resumeHold, "--actor", "agent:builder", "--interrupted", "--reason", "Interrupted again", "--idempotency-key", "second-park"), "hold.park")
	// Usage on a task outside the approved epic must not exclude its session.
	other, _, otherHold := landingReviewUnrelatedBuilder(t, f)
	lifecycleResult(t, other.run("--json", "usage", "record", "--hold", otherHold, "--actor", "agent:alias", "--tool", "codex", "--tool-output", output, "--idempotency-key", "fresh-session-usage"), "usage.record")
	o := reviewRunOptions(f, epic)
	b := *readLandingEvidence(t, o).Binding
	before := startEventCount(t, f.workspace)
	if _, err := epicwork.RecordLandingReview(o, b, landingReviewInput(epicreview.Primary, "agent:alias", "resumed-session")); err == nil || !strings.Contains(err.Error(), "recorded session for task "+task) || startEventCount(t, f.workspace) != before {
		t.Fatalf("resumed builder session relabelled as a reviewer: %v", err)
	}
	recordWholeReview(t, o, b, epicreview.Primary, "agent:alias", "fresh-session")
}

func landingReviewUnrelatedBuilder(t *testing.T, f *statusFixture) (*statusFixture, string, string) {
	t.Helper()
	other := *f
	other.workspace = gittest.AddWorktree(t, f.workspace)
	created, _ := lifecycleResult(t, other.run("--json", "issue", "create", "--kind", "task", "--title", "Unrelated work", "--lane", "routine", "--actor", "human:mark", "--idempotency-key", "other-task"), "issue.create")
	otherTask := created["issue"].(map[string]any)["id"].(string)
	claimed, _ := lifecycleResult(t, other.run("--json", "next", "--claim", "--actor", "agent:alias", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if claimed["task"].(map[string]any)["id"] != otherTask {
		t.Fatalf("expected unrelated task: %v", claimed)
	}
	otherHold := claimed["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, other.run("--json", "start", "--hold", otherHold, "--actor", "agent:alias", "--idempotency-key", "other-start"), "task.start")
	return &other, otherTask, otherHold
}

func TestPreApprovalRehearsalLandingReviewWaitingSession(t *testing.T) {
	t.Parallel()
	f, epic, task, resumeHold := landingReviewResumedBuilder(t)
	// Only the waiting key identifies this resumed session: no usage, checks
	// or hand-off were recorded.
	parked, _ := lifecycleResult(t, f.run("--json", "park", "--hold", resumeHold, "--actor", "agent:builder", "--waiting", "Which rule applies?", "--idempotency-key", "resumed-session-waiting"), "hold.park")
	if parked["task_id"] != task || parked["hold_id"] != resumeHold || parked["mode"] != "waiting" {
		t.Fatalf("question did not identify the resumed hold: %v", parked)
	}
	answered, _ := lifecycleResult(t, f.run("--json", "answer", task, "Use the agreed rule.", "--actor", "human:mark", "--idempotency-key", "resumed-question-answer"), "task.answer")
	if answered["question_id"] != parked["question_id"] {
		t.Fatalf("answer did not resolve the parked question: %v", answered)
	}

	// A waiting key on an unrelated task does not exclude its session.
	other, otherTask, otherHold := landingReviewUnrelatedBuilder(t, f)
	lifecycleResult(t, other.run("--json", "park", "--hold", otherHold, "--actor", "agent:alias", "--waiting", "Which rule applies here?", "--idempotency-key", "fresh-session-waiting"), "hold.park")
	lifecycleResult(t, other.run("--json", "answer", otherTask, "Use the agreed rule.", "--actor", "human:mark", "--idempotency-key", "other-question-answer"), "task.answer")

	o := reviewRunOptions(f, epic)
	b := *readLandingEvidence(t, o).Binding
	before := startEventCount(t, f.workspace)
	if _, err := epicwork.RecordLandingReview(o, b, landingReviewInput(epicreview.Primary, "agent:alias", "resumed-session")); err == nil || !strings.Contains(err.Error(), "built task "+task) || startEventCount(t, f.workspace) != before {
		t.Fatalf("resumed builder identified by a waiting question was not refused without a write: %v", err)
	}
	recordWholeReview(t, o, b, epicreview.Primary, "agent:alias", "fresh-session")
}

func TestPreApprovalRehearsalLandingReviewPair(t *testing.T) {
	t.Parallel()
	first, task := epicMergePair(t)
	second := secondEpicMergeFixture(t, first, task, first.request.Base, true)
	o := reviewRunOptions(first.f, first.epic)
	b := *readLandingEvidence(t, o).Binding
	// Distinct review sessions on both tasks exercise the entire approved
	// plan, regardless of the order of the generated task IDs.
	for _, tc := range []struct{ task, session string }{
		{first.task, "separate-session"},
		{second.task, "second-separate-session"},
	} {
		before := startEventCount(t, first.f.workspace)
		_, err := epicwork.RecordLandingReview(o, b, landingReviewInput(epicreview.Primary, "agent:alias", tc.session))
		if err == nil || !strings.Contains(err.Error(), "already reviewed task "+tc.task) || startEventCount(t, first.f.workspace) != before {
			t.Fatalf("task %s review session %s was not refused without a write: %v", tc.task, tc.session, err)
		}
	}
	recordWholeReview(t, o, b, epicreview.Primary, "agent:alias", "fresh-session")
}

func TestPreApprovalRehearsalLandingReviewChanges(t *testing.T) {
	t.Parallel()
	for _, stream := range []string{epicreview.Primary, epicreview.Separate} {
		t.Run(stream, func(t *testing.T) {
			t.Parallel()
			f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if approved.err != nil {
				t.Fatalf("pre-approval: %#v", approved)
			}
			o := reviewRunOptions(f, epic)
			b := *readLandingEvidence(t, o).Binding
			if stream == epicreview.Separate {
				recordWholeReview(t, o, b, epicreview.Primary, "agent:reviewer", "primary")
			}
			input := landingReviewInput(stream, "agent:reviewer", "changes")
			input.Verdict = "CHANGES"
			input.Findings = []reviewrecord.FindingInput{{Profile: "code", Severity: "major", Summary: "Whole-epic defect", Evidence: "Combined changes disagree", Fix: "Resolve the conflict"}}
			receipt, err := epicwork.RecordLandingReview(o, b, input)
			if err != nil || receipt.Review == nil || receipt.Review.Verdict != "CHANGES" || len(receipt.Review.Findings) != 1 || receipt.Review.Findings[0].Summary != "Whole-epic defect" {
				t.Fatalf("review asking for changes lost its finding: %+v %v", receipt, err)
			}
			if stream == epicreview.Primary {
				before := startEventCount(t, f.workspace)
				if _, err := epicwork.RecordLandingReview(o, b, landingReviewInput(epicreview.Separate, "agent:reviewer", "separate")); err == nil || !strings.Contains(err.Error(), "approving primary") || startEventCount(t, f.workspace) != before {
					t.Fatalf("separate review counted after primary changes: %v", err)
				}
			}
			if _, err := epicwork.RecordLandingRollback(o, b, "Revert the whole epic."); err != nil {
				t.Fatal(err)
			}
			before := startEventCount(t, f.workspace)
			if _, err := epicwork.RecordLandingReview(o, b, landingReviewInput(epicreview.Judge, "agent:judge", "judge")); err == nil || !strings.Contains(err.Error(), "two approving reviews") || startEventCount(t, f.workspace) != before {
				t.Fatalf("judge counted after %s changes: %v", stream, err)
			}
			if readLandingEvidence(t, o).Complete {
				t.Fatal("changes verdict counted as approval")
			}
		})
	}
}
