//go:build fid_epic_rehearsal

package main

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalLandingReviewSchedulesFix(t *testing.T) {
	t.Parallel()
	m, o, b := finishedReviewFixture(t)
	in := landingReviewInput(epicreview.Primary, "agent:reviewer", "landing-fix-primary")
	in.Verdict = "CHANGES"
	in.Findings = []reviewrecord.FindingInput{{Profile: "code", Severity: "major", Summary: "Combined behavior is wrong", Evidence: "The combined work returns the old result", Fix: "Correct work.go"}}
	review, err := epicwork.SubmitLandingReview(o, b.RunID, rehearsalSubmission(t, o, b, in))
	if err != nil {
		t.Fatal(err)
	}
	before := startEventCount(t, m.f.workspace)
	if _, err := mergework.RecordLandingFix(t.Context(), m.options, b, mergework.LandingFixRequest{PR: m.facts.PR.URL, ReviewID: "ELR-missing"}, m.runner(t)); err == nil ||
		!strings.Contains(err.Error(), "exact landing binding") || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("unrecorded review could create a fix: %v", err)
	}
	plan, err := epicwork.CollectLanding(t.Context(), o, b.RunID, b.Head, b.Base, m.facts.PR.URL, m.runner(t))
	if err != nil || plan.State != "repair" {
		t.Fatalf("whole-epic finding did not schedule a repair: %+v %v", plan, err)
	}
	status, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	repair := status["epic_run"].(map[string]any)["repair"].(map[string]any)
	fix := repair["landing_fix"].(map[string]any)
	if fix["review_id"] != review.ID || repair["base"] != b.Head || repair["tree"] != b.Tree || plan.RepairID != repair["repair_id"] {
		t.Fatalf("repair differs from reviewed landing: %v", repair)
	}
	id := repair["repair_id"].(string)
	assertLandingSourceFindingOpen(t, m, review.ID)
	next, _ := lifecycleResult(t, m.f.run("--json", "next", "--epic", m.epic), "next.get")
	if next["kind"] != "new" || next["task"].(map[string]any)["id"] != id || next["task"].(map[string]any)["lane"] != "assured" {
		t.Fatalf("fix was not selected as Assured builder work: %v", next)
	}
	again, err := epicwork.CollectLanding(t.Context(), o, b.RunID, b.Head, b.Base, m.facts.PR.URL, m.runner(t))
	if err == nil || again.Binding != nil {
		t.Fatalf("created duplicate repair: %+v %v", again, err)
	}
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatal(rebuilt.stderr)
	}
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", id), "issue.show")
	if !reflect.DeepEqual(shown["epic_repair"], repair) {
		t.Fatalf("rebuild lost the fix: %v", shown)
	}
	source := shown["epic_fix_review"].(map[string]any)
	if source["id"] != review.ID || source["review"].(map[string]any)["findings"].([]any)[0].(map[string]any)["fix"] != "Correct work.go" {
		t.Fatalf("builder lacks the source findings: %v", source)
	}
	finishLandingFix(t, m, o, b, id, review.ID)
}

func TestPreApprovalRehearsalLandingReviewRemainsOpenWithoutVerifiedFix(t *testing.T) {
	t.Parallel()
	m, o, b := finishedReviewFixture(t)
	in := landingReviewInput(epicreview.Primary, "agent:reviewer", "unverified-fix-primary")
	in.Verdict = "CHANGES"
	in.Findings = []reviewrecord.FindingInput{{Profile: "code", Severity: "major", Summary: "Combined behavior is wrong", Evidence: "Wrong combined result", Fix: "Correct work.go"}}
	review, err := submitWholeReview(t, o, b, in)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := epicwork.CollectLanding(t.Context(), o, b.RunID, b.Head, b.Base, m.facts.PR.URL, m.runner(t))
	if err != nil || plan.State != "repair" || plan.RepairID == "" {
		t.Fatalf("expected a repair: %+v %v", plan, err)
	}
	assertLandingSourceFindingOpen(t, m, review.ID)
	permit := prepareLandingFixMerge(t, m, b, plan.RepairID)
	attempt, err := mergework.RecordEpicMergeAttempt(t.Context(), m.options, permit, m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	assertLandingSourceFindingOpen(t, m, review.ID)
	m.remote["pr"].(map[string]any)["state"] = "CLOSED"
	observed, err := mergework.ObserveEpicMerge(t.Context(), m.options, attempt.ID, m.runner(t))
	if err == nil || observed.ID == "" || observed.State != "CLOSED" || observed.InEpic {
		t.Fatalf("close must record an unsuccessful observation: %+v %v", observed, err)
	}
	assertLandingSourceFindingOpen(t, m, review.ID)
}

func assertLandingSourceFindingOpen(t *testing.T, m *epicPermitFixture, reviewID string) {
	t.Helper()
	report, _ := lifecycleResult(t, m.f.run("--json", "epic", "report", m.epic), "epic.report")
	reportFact(t, report, "OPEN FINDINGS", "", reviewID, "major", "Combined behavior is wrong")
}

func TestPreApprovalRehearsalLandingCISchedulesFix(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	head, base := recordEpicHistoryMerge(t, m), m.request.Base
	pr := landingRemote(t, m, head, base)
	o := reviewRunOptions(m.f, m.epic)
	runID := m.request.Target.RunID
	setLandingFailure(m, head)
	plan, err := epicwork.CollectLanding(t.Context(), o, runID, head, base, pr, m.runner(t))
	if err != nil || plan.State != "repair" || plan.CICurrent || plan.RepairID == "" {
		t.Fatalf("failed landing CI did not schedule a repair: %+v %v", plan, err)
	}
	status, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	repair := status["epic_run"].(map[string]any)["repair"].(map[string]any)
	fix := repair["landing_fix"].(map[string]any)
	failure := fix["failure"].(map[string]any)
	if fix["pr"] != pr || failure["check"] != "tests (1)" || failure["job_id"] != float64(202) ||
		failure["run_id"] != float64(23) || failure["attempt"] != float64(1) || failure["check_run_id"] != float64(102) {
		t.Fatalf("fix lost failed CI identity: %v", fix)
	}
	b := epicrecord.LandingBinding{EpicID: m.epic, RunID: runID, ApprovalID: runID, Head: head, Base: base, Tree: m.tree}
	finishLandingFix(t, m, o, b, repair["repair_id"].(string), "")
}

// The fix uses the real task lifecycle and the existing merge gate. Only GitHub
// and the CI processes outside the ledger are represented by fixture evidence.
func prepareLandingFixMerge(t *testing.T, m *epicPermitFixture, old epicrecord.LandingBinding, id string) mergework.EpicMergePermit {
	t.Helper()
	ctx := t.Context()
	hold := claimReportTask(t, m.f, m.epic, id)
	lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "fix-start"), "task.start")
	identityGit(t, m.f.workspace, "checkout", "--detach", old.Head)
	writeBackupTestFile(t, filepath.Join(m.f.workspace, "work.go"), "fixed combined work\n")
	identityGit(t, m.f.workspace, "add", "work.go")
	runGitForTest(t, m.f.workspace, "commit", "-qm", "Fix combined work")
	head := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	tree := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD^{tree}"))
	pr := &github.PullRequest{Number: 64, URL: "https://github.com/example/practice/pull/64", State: "OPEN", HeadSHA: head, BaseSHA: old.Head, BaseRef: m.request.Target.Branch, Body: "Correct combined work.\n\n## Rollback\nRevert the fix."}
	m.facts = doneeval.GitHubFacts{PR: pr}
	checked, _ := lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "fix-check"), "check.execute")
	if len(checked["checks"].([]any)) != 1 {
		t.Fatalf("fix checks missing: %v", checked)
	}
	h, _ := lifecycleResult(t, runEpicTargetHandoff(t, m.f, doneRunner(t, m.facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "fix-handoff", "--pr", pr.URL), "task.handoff")
	m.options.TaskID = id
	m.request.Base, m.request.Head, m.request.PR, m.request.HandoffID = old.Head, head, pr.URL, h["handoff_id"].(string)
	m.tree = tree
	m.remote = m.greenResponses(t)
	m.greenDefault(t, old.Base)
	m.remote["git/ref/heads/trunk"] = practiceBranchRef("trunk", old.Base)
	if _, err := mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t)); err == nil || !strings.Contains(err.Error(), "primary review") {
		t.Fatalf("fix without primary review: %v", err)
	}
	in := reviewInput()
	in["reviewer"].(map[string]any)["session_id"] = "fix-primary"
	lifecycleResult(t, recordReviewTask(t, m.f, in, "fix-primary", "agent:reviewer", id), "review.record")
	if _, err := mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t)); err == nil || !strings.Contains(err.Error(), "separate review") {
		t.Fatalf("fix without separate review: %v", err)
	}
	in = reviewInput()
	in["stream"] = "separate"
	in["reviewer"].(map[string]any)["session_id"] = "fix-separate"
	lifecycleResult(t, recordReviewTask(t, m.f, in, "fix-separate", "agent:reviewer", id), "review.record")
	if _, err := mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t)); err == nil || !strings.Contains(err.Error(), "judge's MERGE") {
		t.Fatalf("fix without judge: %v", err)
	}
	in = judgeInput("MERGE")
	delete(in, "lane_raise")
	in["reviewer"].(map[string]any)["session_id"] = "fix-judge"
	lifecycleResult(t, recordReviewTask(t, m.f, in, "fix-judge", "agent:sol-judge", id), "review.record")
	permit := m.permit(t)
	if permit.Update == nil || permit.Update.RepairID != id || len(permit.ReviewIDs) != 3 || len(permit.CheckIDs) != 1 ||
		!reflect.DeepEqual(permit.RepairPaths, []string{"work.go"}) {
		t.Fatalf("fix permit lacks task evidence: %+v", permit)
	}
	return permit
}

func finishLandingFix(t *testing.T, m *epicPermitFixture, o epicwork.Options, old epicrecord.LandingBinding, id, sourceReview string) string {
	t.Helper()
	ctx := t.Context()
	prepareLandingFixMerge(t, m, old, id)
	tree := m.tree
	merged := recordEpicHistoryMerge(t, m)
	assertEpicTaskState(t, m.f.workspace, id, "in_epic")
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
	if err := mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, old.RunID, m.runner(t)); err != nil {
		t.Fatalf("accounted fix refused: %v", err)
	}
	plan, err := epicwork.LandingPlan(o, old.RunID)
	if err != nil || plan.Binding == nil || plan.Binding.Head != merged || plan.Binding.Tree != tree || plan.CICurrent ||
		len(plan.MissingChecks) != 1 || plan.WholeReview.Next != "primary" || len(plan.WholeReview.Records) != 0 {
		t.Fatalf("new landing reused superseded evidence: %+v %v", plan, err)
	}
	b := collectReviewFixture(t, m, merged, old.Base)
	if b.Head != merged || b.Tree != tree {
		t.Fatalf("fresh collection has wrong binding: %+v", b)
	}
	primary := landingReviewInput(epicreview.Primary, "agent:reviewer", "new-landing-primary")
	if _, err := submitWholeReview(t, o, b, primary); err != nil {
		t.Fatal(err)
	}
	if _, err := submitWholeRollback(o, b, rehearsalRollback); err != nil {
		t.Fatal(err)
	}
	if _, err := submitWholeReview(t, o, b, landingReviewInput(epicreview.Separate, "agent:reviewer", "new-landing-separate")); err != nil {
		t.Fatal(err)
	}
	if _, err := submitWholeReview(t, o, b, landingReviewInput(epicreview.Judge, "agent:judge", "new-landing-judge")); err != nil {
		t.Fatal(err)
	}
	plan, err = epicwork.LandingPlan(o, old.RunID)
	if err != nil || plan.WholeReview.Next != "complete" || !plan.CICurrent {
		t.Fatalf("new decision page is incomplete: %+v %v", plan, err)
	}
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatal(rebuilt.stderr)
	}
	report, _ := lifecycleResult(t, m.f.run("--json", "epic", "report", m.epic), "epic.report")
	reportFact(t, report, "CONFLICTS", id, "reviewed landing fix", merged)
	if sourceReview != "" {
		reportFact(t, report, "CONFLICTS", id, sourceReview, "Combined behavior is wrong")
		for _, raw := range report["sections"].([]any) {
			section := raw.(map[string]any)
			if section["heading"] == "OPEN FINDINGS" && strings.Contains(encodeTestJSON(t, section), sourceReview) {
				t.Fatalf("verified fix still leaves the returned review open: %v", section)
			}
		}
	}
	imported := assertUpdateRecovery(t, m)
	shown, _ := lifecycleResult(t, executeCommandForTest(imported, "--json", "show", id), "issue.show")
	if shown["epic_repair"].(map[string]any)["base"] != old.Head || shown["epic_merge"] == nil {
		t.Fatalf("import lost the repair and its merge: %v", shown)
	}
	if sourceReview != "" && shown["epic_fix_review"].(map[string]any)["id"] != sourceReview {
		t.Fatalf("import lost the original findings: %v", shown)
	}
	return imported
}

func setLandingFailure(m *epicPermitFixture, head string) (map[string]any, map[string]any) {
	workflow := m.remote["actions/runs/23"].(map[string]any)
	workflow["conclusion"] = "failure"
	checks := m.remote["commits/"+head+"/check-runs?filter=all&per_page=100"].([]any)[0].(map[string]any)["check_runs"].([]map[string]any)
	jobs := m.remote[practiceAttemptJobs].([]any)[0].(map[string]any)["jobs"].([]map[string]any)
	checks[2]["conclusion"], jobs[2]["conclusion"] = "failure", "failure"
	return workflow, jobs[2]
}

func TestPreApprovalRehearsalLandingFailureWhileWorkflowFinishes(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	head, base := recordEpicHistoryMerge(t, m), m.request.Base
	landingRemote(t, m, head, base)
	o := reviewRunOptions(m.f, m.epic)
	b := epicrecord.LandingBinding{EpicID: m.epic, RunID: m.request.Target.RunID, Head: head, Base: base}
	workflow, _ := setLandingFailure(m, b.Head)
	workflow["status"], workflow["conclusion"] = "in_progress", ""
	checks := m.remote["commits/"+head+"/check-runs?filter=all&per_page=100"].([]any)[0].(map[string]any)["check_runs"].([]map[string]any)
	checks[3]["conclusion"], m.jobs()[3]["conclusion"] = "skipped", "skipped"
	before := startEventCount(t, m.f.workspace)
	plan, err := epicwork.CollectLanding(t.Context(), o, b.RunID, b.Head, b.Base, m.facts.PR.URL, m.runner(t))
	if err != nil || plan.State != "waiting-ci" || plan.CICurrent || plan.RepairID != "" ||
		startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("red job on a running workflow must wait without reserving a repair: %+v %v", plan, err)
	}

	workflow["status"], workflow["conclusion"] = "completed", "failure"
	plan, err = epicwork.CollectLanding(t.Context(), o, b.RunID, b.Head, b.Base, m.facts.PR.URL, m.runner(t))
	if err != nil || plan.State != "repair" || plan.RepairID == "" || plan.CICurrent {
		t.Fatalf("completed failure must reserve a repair: %+v %v", plan, err)
	}
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", plan.RepairID), "issue.show")
	failed := shown["epic_repair"].(map[string]any)["landing_fix"].(map[string]any)["failure"].(map[string]any)
	if failed["check"] != "tests (1)" || failed["run_id"] != float64(23) || failed["attempt"] != float64(1) ||
		failed["job_id"] != float64(202) || failed["check_run_id"] != float64(102) {
		t.Fatalf("repair lost the exact completed failure: %v", failed)
	}
}

func TestPreApprovalRehearsalLandingFailureMustBeCurrent(t *testing.T) {
	t.Parallel()
	m, o, b := finishedReviewFixture(t)
	workflow, job := setLandingFailure(m, b.Head)
	before := startEventCount(t, m.f.workspace)
	runner := m.runner(t)
	refuse := func(runner github.Runner) {
		t.Helper()
		plan, err := epicwork.CollectLanding(t.Context(), o, b.RunID, b.Head, b.Base, m.facts.PR.URL, runner)
		if err == nil || plan.RepairID != "" || startEventCount(t, m.f.workspace) != before {
			t.Fatalf("unconfirmed failure created repair work: %+v %v", plan, err)
		}
	}
	// A failed check for another tested base cannot return this landing.
	pull := workflow["pull_requests"].([]any)[0].(map[string]any)
	base := pull["base"].(map[string]any)
	base["sha"] = b.Head
	refuse(runner)
	base["sha"] = b.Base
	job["check_run_url"] = "https://api.github.com/repos/example/practice/check-runs/999"
	refuse(runner)
	job["check_run_url"] = "https://api.github.com/repos/example/practice/check-runs/102"
	// A different job in the second observation is not the same failure.
	observations := 0
	plan, err := epicwork.CollectLanding(t.Context(), o, b.RunID, b.Head, b.Base, m.facts.PR.URL, func(ctx context.Context, args, env []string) github.Result {
		if len(args) > 5 && args[5] == "repos/"+practiceRepo+"/"+practiceAttemptJobs {
			observations++
			if observations == 2 {
				job["id"] = 999
			}
		}
		return runner(ctx, args, env)
	})
	if observations != 2 || err != nil || plan.State != "waiting-ci" || plan.CICurrent || plan.RepairID != "" || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("changed failure should await a fresh observation: %d reads, %+v %v", observations, plan, err)
	}
	status, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	if status["epic_run"].(map[string]any)["repair"] != nil {
		t.Fatalf("refused failure reserved a repair: %v", status)
	}
}

func TestPreApprovalRehearsalLandingSeparateReviewSchedulesFix(t *testing.T) {
	t.Parallel()
	m, o, b := finishedReviewFixture(t)
	primary := landingReviewInput(epicreview.Primary, "agent:reviewer", "fix-source-primary")
	approved, err := submitWholeReview(t, o, b, primary)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := submitWholeRollback(o, b, rehearsalRollback); err != nil {
		t.Fatal(err)
	}
	in := landingReviewInput(epicreview.Separate, "agent:reviewer", "fix-source-separate")
	in.Verdict = "CHANGES"
	in.Findings = []reviewrecord.FindingInput{{Profile: "code", Severity: "major", Summary: "Separate review finds bug", Evidence: "The combined result fails", Fix: "Fix combined work"}}
	changes, err := submitWholeReview(t, o, b, in)
	if err != nil {
		t.Fatal(err)
	}
	before := startEventCount(t, m.f.workspace)
	if _, err := mergework.RecordLandingFix(t.Context(), m.options, b, mergework.LandingFixRequest{PR: m.facts.PR.URL, ReviewID: approved.ID}, m.runner(t)); err == nil ||
		!strings.Contains(err.Error(), "changes review") || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("approving review authorized a fix: %v", err)
	}
	draft := m.remote["pr"].(map[string]any)
	draft["headRefOid"] = b.Base
	if _, err := mergework.RecordLandingFix(t.Context(), m.options, b, mergework.LandingFixRequest{PR: m.facts.PR.URL, ReviewID: changes.ID}, m.runner(t)); err == nil ||
		!strings.Contains(err.Error(), "exact landing draft") || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("review of another draft head authorized a fix: %v", err)
	}
	draft["headRefOid"] = b.Head
	// The first view is exact, but the draft can move while fid confirms
	// the branch tips. A final PR read must still match that first view.
	runner := m.runner(t)
	reads := 0
	_, err = mergework.RecordLandingFix(t.Context(), m.options, b, mergework.LandingFixRequest{PR: m.facts.PR.URL, ReviewID: changes.ID}, func(ctx context.Context, args, env []string) github.Result {
		if len(args) > 2 && args[0] == "pr" && args[1] == "view" {
			reads++
			if reads == 2 {
				draft["baseRefOid"] = b.Head
			}
		}
		return runner(ctx, args, env)
	})
	if reads != 2 || err == nil || !strings.Contains(err.Error(), "landing draft changed before fix creation") || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("changed final draft view created repair work: %d reads, %v", reads, err)
	}
	draft["baseRefOid"] = b.Base
	plan, err := epicwork.CollectLanding(t.Context(), o, b.RunID, b.Head, b.Base, m.facts.PR.URL, m.runner(t))
	if err != nil || plan.State != "repair" || plan.RepairID == "" {
		t.Fatalf("separate changes did not schedule a repair: %+v %v", plan, err)
	}
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", plan.RepairID), "issue.show")
	if shown["epic_fix_review"].(map[string]any)["id"] != changes.ID {
		t.Fatalf("fix has wrong separate review source: %v", shown)
	}
}

func TestPreApprovalRehearsalLandingFixRequiresFinishedPlan(t *testing.T) {
	t.Parallel()
	m, _ := epicMergePair(t)
	head, base := recordEpicHistoryMerge(t, m), m.request.Base
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, q)
	fix := epicrun.LandingFix{PR: "https://github.com/example/practice/pull/77",
		Failure: &github.EpicFailure{Check: "quality", RunID: 23, Attempt: 1, JobID: 205, CheckRunID: 105}}
	ci := m.remote["actions/runs?head_sha="+base+"&per_page=100&page=1&branch=trunk&event=push"].(map[string]any)["runs"].([]github.WorkflowRun)
	repair := epicrun.Repair{RunID: m.request.Target.RunID, ApprovalID: m.request.Target.RunID, Actor: "agent:loop", CI: ci,
		Update: epicrun.Update{EpicID: m.epic, Base: head, Main: policy.Source{Ref: "origin/trunk", Commit: base}, Tree: m.tree,
			Conflicts: []string{}, RepairID: "FID-probe", Reason: "Landing draft CI failed quality at https://github.com/example/practice/actions/runs/23/job/205 (attempt 1)", LandingFix: &fix}}
	if err := epicmerge.AdmitRepair(q, repair); err == nil || !strings.Contains(err.Error(), "all planned tasks in the epic") {
		t.Fatalf("replay admitted a whole-epic fix before the last planned task: %v", err)
	}
}

func TestPreApprovalRehearsalLandingFixCombinesSources(t *testing.T) {
	t.Parallel()
	m, o, b := finishedReviewFixture(t)
	in := landingReviewInput(epicreview.Primary, "agent:reviewer", "both-sources-primary")
	in.Verdict = "CHANGES"
	in.Findings = []reviewrecord.FindingInput{{Profile: "code", Severity: "major", Summary: "Combined behavior is wrong", Evidence: "Wrong result", Fix: "Correct work.go"}}
	review, err := submitWholeReview(t, o, b, in)
	if err != nil {
		t.Fatal(err)
	}
	setLandingFailure(m, b.Head)
	plan, err := epicwork.CollectLanding(t.Context(), o, b.RunID, b.Head, b.Base, m.facts.PR.URL, m.runner(t))
	if err != nil || plan.State != "repair" {
		t.Fatalf("two current repair sources were not returned: %+v %v", plan, err)
	}
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", plan.RepairID), "issue.show")
	fix := shown["epic_repair"].(map[string]any)["landing_fix"].(map[string]any)
	if fix["review_id"] != review.ID || fix["failure"] == nil {
		t.Fatalf("one repair must carry both current problems: %v", fix)
	}
}

func TestPreApprovalRehearsalLandingFixStopsOnRedMain(t *testing.T) {
	t.Parallel()
	m, o, b := finishedReviewFixture(t)
	in := landingReviewInput(epicreview.Primary, "agent:reviewer", "red-main-primary")
	in.Verdict = "CHANGES"
	in.Findings = []reviewrecord.FindingInput{{Profile: "code", Severity: "major", Summary: "Combined problem", Evidence: "Wrong result", Fix: "Correct work.go"}}
	review, err := submitWholeReview(t, o, b, in)
	if err != nil {
		t.Fatal(err)
	}
	ci := m.remote["actions/runs?head_sha="+b.Base+"&per_page=100&page=1&branch=trunk&event=push"].(map[string]any)["runs"].([]github.WorkflowRun)
	ci[0].Conclusion = "failure"
	_, err = mergework.RecordLandingFix(t.Context(), m.options, b, mergework.LandingFixRequest{PR: m.facts.PR.URL, ReviewID: review.ID}, m.runner(t))
	if err == nil || !strings.Contains(err.Error(), "default branch CI is not green") {
		t.Fatalf("red main admitted a fix: %v", err)
	}
	ci[0].Conclusion = "success"
	ci[0].Attempt = 2
	assertRunStopped(t, m, "default branch CI", "fid merge clear")
}
