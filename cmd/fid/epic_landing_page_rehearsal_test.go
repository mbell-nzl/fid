//go:build fid_epic_rehearsal

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalLandingDecisionPage(t *testing.T) {
	t.Parallel()
	failValidation := filepath.Join(t.TempDir(), "fail-validation")
	m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, func(f *statusFixture, epic, _ string) {
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Inspect installed work", "--verifier", "review:code", "--after-landing", "Needs installation", "--actor", "human:mark", "--idempotency-key", "later"), "epic.validation.add")
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Check the combined result", "--verifier", "check:unit", "--actor", "human:mark", "--idempotency-key", "before-check"), "epic.validation.add")
	}, func(raw string) string {
		raw = strings.ReplaceAll(raw, "checks = ['unit']", "checks = ['unit', 'changed-go', 'changed-doc']")
		raw = strings.Replace(raw, "run = ['true']", "run = ['test', '!', '-e', "+strconv.Quote(failValidation)+"]", 1)
		return raw + "\n[checks.changed-go]\nrun = ['true']\ntimeout = '1m'\nwhen_changed = ['**/*.go']\n" +
			"\n[checks.changed-doc]\nrun = ['true']\ntimeout = '1m'\nwhen_changed = ['**/*.md']\n"
	})
	head, base := recordEpicHistoryMerge(t, m), m.request.Base
	pr := landingRemote(t, m, head, base)
	o := reviewRunOptions(m.f, m.epic)
	runID := m.request.Target.RunID
	binding := map[string]any{"epic_id": m.epic, "run_id": runID, "approval_id": runID, "head": head, "base": base, "tree": m.tree}
	primary := landingReviewInput(epicreview.Primary, "agent:reviewer", "page-primary")
	primary.Purpose = "Combined changes meet the plan"
	assessment := map[string]any{
		"commits":           map[string]string{m.request.Head: "Task implementation", head: "Recorded task merge"},
		"later_validations": map[string]any{"V2": map[string]any{"confirmed": true, "reason": "Installation requires landed work"}},
		"check_effect":      "not-weakened", "check_reason": "All original assertions still run", "rollback": "Revert the epic merge",
	}
	input := map[string]any{"binding": binding, "review": primary, "assessment": assessment}
	file := filepath.Join(t.TempDir(), "review.json")
	submit := func(in map[string]any) commandExecutionResult {
		t.Helper()
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		writeBackupTestFile(t, file, string(raw))
		return m.f.run("--json", "merge", "epic-landing", m.epic, runID, "--actor", "agent:loop", "--review-input", file)
	}
	refuse := func(in map[string]any, want string) {
		t.Helper()
		before := startEventCount(t, m.f.workspace)
		result := submit(in)
		if result.err == nil || !strings.Contains(result.stderr, want) || startEventCount(t, m.f.workspace) != before {
			t.Fatalf("want refusal %q without receipt: %+v", want, result)
		}
	}
	refuse(input, "checks and CI")
	b := epicrecord.LandingBinding{EpicID: m.epic, RunID: runID, ApprovalID: runID, Head: head, Base: base, Tree: m.tree}
	assertLandingPageReplayAdmission(t, m, b, primary, "checks and CI", failValidation)
	if _, err := epicwork.CollectLanding(context.Background(), o, runID, head, base, pr, m.runner(t)); err != nil {
		t.Fatal(err)
	}
	refuse(input, "current check validation V3")
	assertLandingPageReplayAdmission(t, m, b, primary, "current check validation V3", failValidation)
	o.IdempotencyKey = "verify-page-check"
	if _, err := epicwork.Verify(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	delete(assessment["commits"].(map[string]string), m.request.Head)
	refuse(input, "every epic commit")
	assessment["commits"].(map[string]string)[m.request.Head] = "Task implementation"
	assessment["commits"].(map[string]string)[strings.Repeat("e", 40)] = "An unrelated commit"
	refuse(input, "every epic commit")
	delete(assessment["commits"].(map[string]string), strings.Repeat("e", 40))
	assessment["check_effect"] = "maybe"
	refuse(input, "check effect")
	assessment["check_effect"] = "not-weakened"
	assessment["later_validations"] = map[string]any{}
	refuse(input, "every later validation")
	assessment["later_validations"] = map[string]any{"V2": map[string]any{"confirmed": false, "reason": "Can run now"}}
	refuse(input, "cannot approve")
	assessment["later_validations"] = map[string]any{"V2": map[string]any{"confirmed": true, "reason": "Installation requires landed work"}}
	binding["base"] = m.request.Head
	refuse(input, "binding changed")
	binding["base"] = base
	primary.Profiles = []string{"code"}
	input["review"] = primary
	refuse(input, "required profile test-adequacy")
	assertLandingPageReplayAdmission(t, m, b, primary, "required profile test-adequacy", failValidation)
	primary.Profiles = []string{"code", "test-adequacy"}
	input["review"] = primary
	var aliased map[string]any
	if err := json.Unmarshal([]byte(encodeTestJSON(t, primary)), &aliased); err != nil {
		t.Fatal(err)
	}
	aliased["Reviewer"] = primary.Reviewer
	input["review"] = aliased
	refuse(input, "duplicate key")
	input["review"] = primary
	assertLandingPageReplayAdmission(t, m, b, primary, "", failValidation)
	legacy, err := epicwork.RecordLandingReview(o, epicreview.ReviewBinding(b), primary)
	if err == nil || !strings.Contains(err.Error(), "head-only") || legacy.ID != "" {
		t.Fatalf("obsolete head-only writer admitted a primary: %+v %v", legacy, err)
	}
	prepared, _ := lifecycleResult(t, submit(input), "merge.epic-landing")
	primaryRecord := prepared["whole_review"].(map[string]any)["records"].([]any)[0].(map[string]any)
	if primaryRecord["assessment"].(map[string]any)["rollback"] != "Revert the epic merge" {
		t.Fatalf("loop's rollback input was lost from the primary receipt: %+v", primaryRecord)
	}
	refuse(map[string]any{"binding": binding, "review": landingReviewInput(epicreview.Separate, "agent:reviewer", "page-separate")}, "expected rollback")
	refuse(map[string]any{"binding": binding, "rollback": "Use an unrelated rollback"}, "differs from the primary")
	lifecycleResult(t, submit(map[string]any{"binding": binding, "rollback": "Revert the epic merge"}), "merge.epic-landing")
	separate := landingReviewInput(epicreview.Separate, "agent:reviewer", "page-separate")
	separate.Profiles = []string{"code"}
	refuse(map[string]any{"binding": binding, "review": separate}, "required profile test-adequacy")
	assertLaterStageReplayRefused(t, m, b, separate, "required profile test-adequacy")
	separate.Profiles = []string{"code", "test-adequacy"}
	lifecycleResult(t, submit(map[string]any{"binding": binding, "review": separate}), "merge.epic-landing")
	judge := landingReviewInput(epicreview.Judge, "agent:judge", "page-judge")
	assertLaterStageReplayRefused(t, m, b, judge, "differs from current check")
	lifecycleResult(t, submit(map[string]any{"binding": binding, "review": judge}), "merge.epic-landing")
	plan, _ := lifecycleResult(t, m.f.run("--json", "merge", "epic-landing", m.epic, runID, "--actor", "agent:loop"), "merge.epic-landing")
	if plan["whole_review"].(map[string]any)["next"] != "complete" || len(plan["missing_validations"].([]any)) != 1 {
		t.Fatalf("decision page does not show the remaining validation: %+v", plan)
	}
	report, _ := lifecycleResult(t, m.f.run("--json", "epic", "report", m.epic), "epic.report")
	reportFact(t, report, "PLAN CHANGES", "", "V3", "confirmed by approval", runID, "human:mark")
	if strings.Contains(encodeTestJSON(t, report), "epic approval missing") {
		t.Fatal("current pre-approval was reported as missing")
	}
	reportFact(t, report, "CI BY COMMIT", m.task, "epic task merge", head, "under pre-approval", "PR tested tree", "run 23")
	for _, section := range report["sections"].([]any) {
		if section.(map[string]any)["heading"] != "CI BY COMMIT" {
			continue
		}
		for _, raw := range section.(map[string]any)["facts"].([]any) {
			fact := raw.(map[string]any)
			if fact["task_id"] == m.task && (strings.Contains(fact["text"].(string), "PR-head CI evidence missing") || strings.Contains(fact["text"].(string), "no matching merge observation")) {
				t.Fatalf("counted epic task reported missing CI: %v", fact)
			}
		}
	}
	reportFact(t, report, "REVIEWER OPINION", "", "Combined changes meet the plan")
	reportFact(t, report, "REVIEWER OPINION", "", m.request.Head, "Task implementation")
	reportFact(t, report, "REVIEWER OPINION", "", "V2", "Installation requires landed work")
	reportFact(t, report, "REVIEWER OPINION", "", "not-weakened", "All original assertions still run")
	reportFact(t, report, "REVIEWER OPINION", "", "Rollback", "Revert the epic merge")
	rollbackFact := reportFact(t, report, "REVIEWS", "", "whole epic", "rollback", "agent:loop")
	if strings.Contains(rollbackFact, "Revert the epic merge") {
		t.Fatalf("review receipt fact contains the reviewer's rollback opinion: %s", rollbackFact)
	}
	reportFact(t, report, "VALIDATIONS", "", "V1", "missing")
	reportFact(t, report, "VALIDATIONS", "", "V2", "Needs installation")
	if strings.Contains(encodeTestJSON(t, report), "private-judge") || strings.Contains(encodeTestJSON(t, plan), "private-judge") {
		t.Fatal("decision page exposed the sealed judge")
	}
	assertLandingReviewRecovery(t, m.f, o, readLandingEvidence(t, o))
	newMain := practiceHistoryCommit(t, m, strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", base+"^{tree}")), "Fetched main during report", base)
	assertLandingReportRefMove(t, m, head, base, newMain)
	newHead := advanceLandingTestMain(t, m, head, base)
	incorporated := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "origin/trunk"))
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
	assertLandingReportRefMove(t, m, newHead, base, incorporated)
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", incorporated)
	fresh, err := epicwork.LandingPlan(o, runID)
	if err != nil || fresh.Binding == nil || fresh.Binding.Head != newHead || fresh.Binding.Tree != m.tree ||
		fresh.WholeReview == nil || fresh.WholeReview.Next != "primary" || len(fresh.WholeReview.Records) != 0 {
		t.Fatalf("same-tree update inherited old page: %+v %v", fresh, err)
	}
	refuse(input, "current approval and branch head")
	assertOtherBindingReviewRefused(t, m, o, *fresh.Binding)
	report, _ = lifecycleResult(t, m.f.run("--json", "epic", "report", m.epic), "epic.report")
	reportFact(t, report, "REVIEWS", "", "judge", "sealed", head, "stale")
	reportFact(t, report, "REVIEWER OPINION", "", "No current whole-epic opinion recorded")
	newPR := landingRemote(t, m, newHead, fresh.Binding.Base)
	if _, err := epicwork.CollectLanding(context.Background(), o, runID, newHead, fresh.Binding.Base, newPR, m.runner(t)); err != nil {
		t.Fatal(err)
	}
	o.IdempotencyKey = "verify-updated-page-check"
	if _, err := epicwork.Verify(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	primary.Reviewer.SessionID = "updated-primary"
	primary.Verdict = "CHANGES"
	primary.Findings = []reviewrecord.FindingInput{{Profile: "code", Severity: "major", Summary: "Validation can run before landing", Evidence: "No installation is needed", Fix: "Change the approved timing"}}
	commits := map[string]string{}
	for _, commit := range fresh.WholeReview.Commits {
		commits[commit] = "Reviewed the updated commit"
	}
	assessment["commits"] = commits
	assessment["later_validations"] = map[string]any{"V2": map[string]any{"confirmed": false, "reason": "No installation is needed"}}
	assessment["check_effect"] = "weakened"
	assessment["check_reason"] = "An assertion no longer runs"
	input["binding"], input["review"] = fresh.Binding, primary
	got, _ := lifecycleResult(t, submit(input), "merge.epic-landing")
	if got["whole_review"].(map[string]any)["next"] != "changes" {
		t.Fatalf("primary CHANGES did not stop page preparation: %+v", got)
	}
	refuse(map[string]any{"binding": fresh.Binding, "review": landingReviewInput(epicreview.Separate, "agent:reviewer", "updated-separate")}, "expected changes")
	report, _ = lifecycleResult(t, m.f.run("--json", "epic", "report", m.epic), "epic.report")
	reportFact(t, report, "REVIEWER OPINION", "", "weakened", "An assertion no longer runs")
	reportFact(t, report, "REVIEWER OPINION", "", "V2", "unconfirmed", "No installation is needed")
	reportFact(t, report, "OPEN FINDINGS", "", "major", "Validation can run before landing")
}

// The same durable primary record is checked when replaying an archive
// without access to its historical Git objects, including known merge commits.
func assertLandingPageReplayAdmission(t *testing.T, m *epicPermitFixture, b epicrecord.LandingBinding, in reviewrecord.Input, want, failValidation string) {
	t.Helper()
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	at := m.f.clock().UTC().Truncate(time.Second)
	a := epicreview.Assessment{Commits: map[string]string{m.request.Head: "Task implementation", b.Head: "Recorded merge"},
		LaterValidations: map[string]epicreview.LaterAssessment{"V2": {Confirmed: true, Reason: "Needs installation"}},
		CheckEffect:      "not-weakened", CheckReason: "Same checks", Rollback: "Revert the epic"}
	r := epicreview.Record{ID: "ELR-admission", Kind: epicreview.Primary, Binding: epicreview.ReviewBinding(b), Landing: &b,
		Review: &in, Assessment: &a, RecordedBy: "agent:loop", At: at.Format(time.RFC3339)}
	evidence, _, err := epiclanding.ReviewEvidence(q, b)
	if want == "" {
		if err != nil {
			t.Fatal(err)
		}
		if len(evidence.Checks) != 2 || evidence.Checks["unit"] == "" || evidence.Checks["changed-go"] == "" || evidence.Checks["changed-doc"] != "" {
			t.Fatalf("frozen requirements did not select the unconditional and changed Go checks: %+v", evidence)
		}
	}
	r.Evidence = &evidence
	admit := func() error { return journal.DryRunProjectEvent(q, landingReviewEvent(t, r)) }
	if want != "" {
		assertReviewReplayAndArchiveRefused(t, m.f, q, r, want)
		return
	}
	if err := admit(); err != nil {
		t.Fatalf("valid exact review receipt refused: %v", err)
	}
	delete(a.Commits, b.Head)
	if err := admit(); err == nil || !strings.Contains(err.Error(), "missing recorded commit") {
		t.Fatalf("replay admitted review missing its recorded epic merge: %v", err)
	}
	a.Commits[b.Head] = "Recorded merge"
	assertReviewReceiptIdentityRefusals(t, m, q, r)
	assertNonCountingReviewRefused(t, m, q, r)
	assertNonCountingValidationRefused(t, m, q, r, failValidation)
}

// A report's Git observations must agree with its opinion and validation
// evidence even if another worktree fetches main while it is assembled.
func assertLandingReportRefMove(t *testing.T, m *epicPermitFixture, head, base, newMain string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shim := t.TempDir()
	// The new page's commit enumeration is a deterministic observation point
	// after the report has captured the landing binding. Move only a local
	// tracking ref in this throwaway repository.
	script := "#!/bin/sh\n" +
		"if [ \"$3\" = rev-list ] && [ \"$4\" = --reverse ] && [ \"$5\" = --topo-order ] && [ \"$6\" = " + shellLiteral(base+".."+head) + " ]; then\n" +
		shellLiteral(git) + " \"$@\" || exit $?\n" + shellLiteral(git) + " -C \"$2\" update-ref refs/remotes/origin/trunk " + shellLiteral(newMain) + "\nexit $?\nfi\n" +
		"exec " + shellLiteral(git) + " \"$@\"\n"
	writeDoneExecutable(t, filepath.Join(shim, "git"), []byte(script))
	command := exec.CommandContext(t.Context(), os.Args[0], "--json", "epic", "report", m.epic)
	command.Dir = m.f.workspace
	command.Env = append(os.Environ(), runAsFIDVariable+"=1", "PATH="+shim+string(os.PathListSeparator)+os.Getenv("PATH"),
		"XDG_CONFIG_HOME="+m.f.configHome, "HOME="+m.f.home)
	out, err := command.CombinedOutput()
	got := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "origin/trunk"))
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
	if got != newMain {
		t.Fatalf("report fixture did not move main: %s", got)
	}
	if err == nil || !strings.Contains(string(out), "landing binding changed while reading decision page") {
		t.Fatalf("report accepted an in-flight binding change: %v\n%s", err, out)
	}
}
