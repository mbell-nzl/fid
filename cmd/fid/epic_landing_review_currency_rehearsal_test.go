//go:build fid_epic_rehearsal

package main

import (
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func TestPreApprovalRehearsalLandingReviewPlanCurrency(t *testing.T) {
	t.Parallel()
	m, o, b := finishedReviewFixture(t)
	f, epic, task := m.f, m.epic, m.task
	approve := func(answer string) map[string]any {
		t.Helper()
		approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, answer, true, true)
		if approved.err != nil {
			t.Fatalf("pre-approval: %#v", approved)
		}
		return decodeCanonicalResult(t, approved.stdout)
	}
	judge := completeLandingReviews(t, o, b, "first")
	addPlanCriterion(t, f, task, "New requirement", 1)
	refuseCurrent := func(want string) {
		t.Helper()
		before := startEventCount(t, f.workspace)
		if _, err := submitWholeRollback(o, b, "Rollback for an outdated plan"); err == nil || !strings.Contains(err.Error(), want) || startEventCount(t, f.workspace) != before {
			t.Fatalf("outdated binding accepted: %v", err)
		}
	}
	refuseCurrent("paused")
	paused := readLandingEvidence(t, o)
	if paused.Complete || paused.Binding != nil || len(paused.Records) != 4 {
		t.Fatalf("paused plan still counted: %+v", paused)
	}
	approve("yes current\n" + epic + "\n")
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
	b = collectReviewFixture(t, m, b.Head, b.Base)
	before := startEventCount(t, f.workspace)
	for _, session := range []string{"first-primary", "first-separate", "first-judge"} {
		if _, err := submitWholeReview(t, o, b, landingReviewInput(epicreview.Primary, "agent:alias", session)); err == nil || !strings.Contains(err.Error(), "fresh session") || startEventCount(t, f.workspace) != before {
			t.Fatalf("renewed approval admitted previous whole-epic review session %s: %v", session, err)
		}
	}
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
	// A run with an actual task merge cannot start over on a fresh branch
	// after withdrawal until that merge has been reconciled.
	refused := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if refused.err == nil || !strings.Contains(refused.stderr, "reconcile prior epic merge attempt") {
		t.Fatalf("new run inherited prior run's merge: %+v", refused)
	}
	if got := readLandingEvidence(t, o); got.Complete || got.Binding != nil || len(got.Records) != 8 {
		t.Fatal("withdrawn run's historical evidence changed")
	}
}

func TestPreApprovalRehearsalLandingReviewChanges(t *testing.T) {
	t.Parallel()
	for _, stream := range []string{epicreview.Primary, epicreview.Separate} {
		t.Run(stream, func(t *testing.T) {
			t.Parallel()
			m, o, b := finishedReviewFixture(t)
			f := m.f
			if stream == epicreview.Separate {
				recordWholeReview(t, o, b, epicreview.Primary, "agent:reviewer", "whole-primary")
				if _, err := submitWholeRollback(o, b, rehearsalRollback); err != nil {
					t.Fatal(err)
				}
			}
			input := landingReviewInput(stream, "agent:reviewer", "changes")
			input.Verdict = "CHANGES"
			input.Findings = []reviewrecord.FindingInput{{Profile: "code", Severity: "major", Summary: "Whole-epic defect", Evidence: "Combined changes disagree", Fix: "Resolve the conflict"}}
			receipt, err := submitWholeReview(t, o, b, input)
			if err != nil || receipt.Review == nil || receipt.Review.Verdict != "CHANGES" || len(receipt.Review.Findings) != 1 || receipt.Review.Findings[0].Summary != "Whole-epic defect" {
				t.Fatalf("review asking for changes lost its finding: %+v %v", receipt, err)
			}
			if stream == epicreview.Primary {
				before := startEventCount(t, f.workspace)
				if _, err := submitWholeReview(t, o, b, landingReviewInput(epicreview.Separate, "agent:reviewer", "whole-separate")); err == nil || !strings.Contains(err.Error(), "expected changes") || startEventCount(t, f.workspace) != before {
					t.Fatalf("separate review counted after primary changes: %v", err)
				}
			}
			if stream == epicreview.Primary {
				if _, err := submitWholeRollback(o, b, rehearsalRollback); err == nil || !strings.Contains(err.Error(), "expected changes") {
					t.Fatalf("rollback counted after primary changes: %v", err)
				}
			}
			before := startEventCount(t, f.workspace)
			if _, err := submitWholeReview(t, o, b, landingReviewInput(epicreview.Judge, "agent:judge", "whole-judge")); err == nil || !strings.Contains(err.Error(), "expected changes") || startEventCount(t, f.workspace) != before {
				t.Fatalf("judge counted after %s changes: %v", stream, err)
			}
			if readLandingEvidence(t, o).Complete {
				t.Fatal("changes verdict counted as approval")
			}
			report, _ := lifecycleResult(t, f.run("--json", "epic", "report", m.epic), "epic.report")
			reportFact(t, report, "OPEN FINDINGS", "", receipt.ID, stream, "major", "Whole-epic defect")
			advanceLandingTestMain(t, m, b.Head, b.Base)
			report, _ = lifecycleResult(t, f.run("--json", "epic", "report", m.epic), "epic.report")
			reportFact(t, report, "OPEN FINDINGS", "", receipt.ID, stream, b.Head, "stale", "major", "Whole-epic defect")
			reportFact(t, report, "REVIEWER OPINION", "", "No current whole-epic opinion recorded")
		})
	}
}

// A run without any task merge can be withdrawn and approved again. Use
// cancelled planned work and a stub CI observation to exercise the recorded
// cross-run session fence without admitting a premature whole-epic review.
func TestPreApprovalRehearsalLandingReviewFreshRunSessions(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	configureEpicTargetMerge(t, f)
	lifecycleResult(t, f.run("--json", "issue", "transition", task, "--to", "cancelled", "--actor", "human:mark", "--reason", "No work needed", "--idempotency-key", "cancel-task"), "issue.transition")
	o := reviewRunOptions(f, epic)
	approve := func() epicrecord.LandingBinding {
		t.Helper()
		result := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
		if result.err != nil {
			t.Fatalf("approve run: %+v", result)
		}
		run := decodeCanonicalResult(t, result.stdout)["run"].(map[string]any)
		head := run["base"].(map[string]any)["commit"].(string)
		branch := run["branch"].(string)
		pr := &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: head, BaseRef: branch}
		m := &epicPermitFixture{f: f, epic: epic, task: task, facts: doneeval.GitHubFacts{PR: pr},
			request: mergework.EpicMergeRequest{Target: epicrecord.TaskTarget{RunID: run["id"].(string), Branch: branch}}, tree: strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", head+"^{tree}"))}
		m.remote = m.greenResponses(t)
		return collectReviewFixture(t, m, head, head)
	}
	first := approve()
	completeLandingReviews(t, o, first, "first-run")
	lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop the run"), "epic.withdraw")
	second := approve()
	if second.RunID == first.RunID || second.Head != first.Head {
		t.Fatalf("new run did not retain its independent approval: %+v %+v", first, second)
	}
	if got := readLandingEvidence(t, o); got.Complete || len(got.Records) != 0 {
		t.Fatalf("new run inherited earlier receipts: %+v", got)
	}
	before := startEventCount(t, f.workspace)
	for _, session := range []string{"first-run-primary", "first-run-separate", "first-run-judge"} {
		if _, err := submitWholeReview(t, o, second, landingReviewInput(epicreview.Primary, "agent:alias", session)); err == nil || !strings.Contains(err.Error(), "fresh session") || startEventCount(t, f.workspace) != before {
			t.Fatalf("new run admitted prior session %s: %v", session, err)
		}
	}
	completeLandingReviews(t, o, second, "second-run")
	if got := readLandingEvidence(t, o); !got.Complete || len(got.Records) != 4 {
		t.Fatalf("new run did not admit its own evidence: %+v", got)
	}
}
