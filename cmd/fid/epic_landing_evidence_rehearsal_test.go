//go:build fid_epic_rehearsal

package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewwork"

	"github.com/mbell-nzl/fid/internal/epicwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalLandingValidationEvidence(t *testing.T) {
	t.Parallel()
	const approvedRecipe = "Inspect the combined epic."
	m := newEpicPermitFixtureWithWork(t, "human:mark", "assured", true, true, true, nil, func(f *statusFixture, epic, _ string) {
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Combined code checks out", "--verifier", "check:unit", "--actor", "human:mark", "--idempotency-key", "before-check"), "epic.validation.add")
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Installed code checks out", "--verifier", "check:unit", "--after-landing", "Needs installation", "--actor", "human:mark", "--idempotency-key", "after-check"), "epic.validation.add")
		commitPlanDocument(t, f, "recipe.md", approvedRecipe)
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Follow the recipe", "--verifier", "human", "--recipe", "recipe.md", "--actor", "human:mark", "--idempotency-key", "before-human"), "epic.validation.add")
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Inspect installation", "--verifier", "human", "--recipe", "recipe.md", "--after-landing", "Needs installation", "--actor", "human:mark", "--idempotency-key", "after-human"), "epic.validation.add")
	}, func(f *statusFixture) string {
		return reportCommit(t, f, "work.go", "recipe.md")
	})
	head := recordEpicHistoryMerge(t, m)
	if got := identityGit(t, m.f.workspace, "show", head+":recipe.md"); got != "Task work\n" {
		t.Fatalf("epic did not change the approved recipe: %q", got)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
	o := epicwork.Options{WorkspaceRoot: m.f.workspace, MigrationsFS: fidmigrations.FS, EpicID: m.epic, Actor: "agent:loop", IdempotencyKey: "verify-landing", Clock: m.f.clock}
	result, err := epicwork.Verify(context.Background(), o)
	if err != nil || len(result.Checks) != 1 || result.Checks[0].Commit != head || result.Checks[0].ValidationID != "V2" || result.Checks[0].Outcome != "passed" {
		t.Fatalf("before-landing check must pass on the exact epic head while tasks are open: %+v, %v", result, err)
	}
	o.Actor, o.ValidationID, o.Reason, o.IdempotencyKey = "human:mark", "V1", "Reviewed the combined work", "pass-landing"
	if _, err := epicwork.Pass(o); err != nil {
		t.Fatalf("person cannot pass before-landing validation: %v", err)
	}
	person := func(v string, actor string) commandExecutionResult {
		return m.f.runWithEpicTerminals("--json", "epic", "validation", "pass", m.epic, v, "--actor", actor, "--reason", "Followed the recipe", "--idempotency-key", "pass-"+v)
	}
	before := startEventCount(t, m.f.workspace)
	for _, input := range []struct{ v, actor string }{{"V4", "agent:loop"}, {"V5", "human:mark"}} {
		if got := person(input.v, input.actor); got.err == nil || startEventCount(t, m.f.workspace) != before {
			t.Fatalf("premature or agent validation passed: %+v", got)
		}
	}
	human, _ := lifecycleResult(t, person("V4", "human:mark"), "epic.validation.pass")
	if binding, ok := human["landing"].(map[string]any); !ok || binding["head"] != head {
		t.Fatalf("human pass does not name the epic head: %v", human)
	}
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", m.epic), "issue.show")
	validation := shown["validations"].([]any)[3].(map[string]any)
	pass := validation["pass"].(map[string]any)
	if validation["id"] != "V4" || validation["recipe_text"] != approvedRecipe || validation["recipe_error"] != nil ||
		pass["recipe_digest"] != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(approvedRecipe))) || pass["commit"] != head {
		t.Fatalf("landing pass must use the displayed approved recipe and cover the changed epic: %v", validation)
	}
	archive := filepath.Join(t.TempDir(), "landing-validations.zip")
	lifecycleResult(t, m.f.run("--json", "export", "create", archive), "export.create")
	older := archiveWithProjectionSchema(t, archive, 64)
	if refused := m.f.run("--json", "export", "validate", older); refused.err == nil || !strings.Contains(refused.stderr, "landing validation evidence requires projection schema 65") {
		t.Fatalf("earlier archive profile admitted landing validation: %+v", refused)
	}
	report, err := epicwork.ReadReport(o)
	if err != nil {
		t.Fatal(err)
	}
	for _, section := range report.Sections {
		if section.Heading != "VALIDATIONS" {
			continue
		}
		for _, id := range []string{"V1", "V2", "V4"} {
			found := false
			for _, fact := range section.Facts {
				found = found || strings.Contains(fact.Text, id+" · current") && strings.Contains(fact.Text, head)
			}
			if !found {
				t.Fatalf("report lacks current exact-head result for %s: %+v", id, section)
			}
		}
	}
}

func TestPreApprovalRehearsalLandingPlan(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, func(f *statusFixture, epic, _ string) {
		approveTestEpic(t, f, epic)
	})
	plan := func() map[string]any {
		t.Helper()
		result, _ := lifecycleResult(t, m.f.run("--json", "merge", "epic-landing", m.epic, m.request.Target.RunID, "--actor", "agent:loop"), "merge.epic-landing")
		return result
	}
	if got := plan(); got["state"] != "not-due" {
		t.Fatalf("unfinished epic admitted to landing: %v", got)
	}
	head := recordEpicHistoryMerge(t, m)
	got := plan()
	binding, ok := got["binding"].(map[string]any)
	if !ok || binding["head"] != head || binding["base"] != m.request.Base || binding["tree"] != m.tree {
		t.Fatalf("landing plan lacks exact binding: %v", got)
	}
	if got["state"] != "collect" || len(got["missing_checks"].([]any)) != 1 || got["missing_checks"].([]any)[0] != "unit" || got["ci_current"] != false {
		t.Fatalf("landing plan inherited task evidence: %v", got)
	}
	// An epic with only a person's validation still has a durable keyed
	// empty verification batch for the same exact head.
	o := reviewRunOptions(m.f, m.epic)
	o.IdempotencyKey = "empty-landing-verify"
	beforeVerify := landingValidationProjection(t, m)
	first, err := epicwork.Verify(context.Background(), o)
	if err != nil || first.Landing == nil || first.Landing.Head != head || first.EventID == "" || first.Replayed || len(first.Checks) != 0 {
		t.Fatalf("empty landing verification: %+v %v", first, err)
	}
	assertEmptyLandingVerifyAdmission(t, beforeVerify, mustReadLastJournalEvent(t, m.f.workspace))
	count := startEventCount(t, m.f.workspace)
	retry, err := epicwork.Verify(context.Background(), o)
	first.Replayed = true
	if err != nil || !reflect.DeepEqual(first, retry) || startEventCount(t, m.f.workspace) != count {
		t.Fatalf("empty landing verification retry: %+v %v", retry, err)
	}
	o.Actor, o.ValidationID, o.Reason, o.IdempotencyKey = "human:mark", "V1", "Reviewed entire epic", "pass-before-landing"
	if _, err := epicwork.Pass(o); err != nil {
		t.Fatal(err)
	}
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	// Even with an ordinary plan approval and the only validation passed,
	// the replay-side closure gate must refuse a pre-landing receipt.
	if _, err := epicplan.CloseEvidence(q, m.epic); err == nil || !strings.Contains(err.Error(), "epic close requires a current passing result for V1") {
		t.Fatalf("ordinary close admitted a pre-landing pass: %v", err)
	}
}

func landingRemote(t *testing.T, m *epicPermitFixture, head, base string) string {
	t.Helper()
	branch := m.request.Target.Branch
	rules := m.remote["rules/branches/"+url.PathEscape(branch)+"?per_page=100"]
	pr := &github.PullRequest{Number: 77, URL: "https://github.com/example/practice/pull/77", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: "trunk"}
	m.facts = doneeval.GitHubFacts{PR: pr}
	m.remote = m.greenResponses(t)
	m.remote["rules/branches/"+url.PathEscape(branch)+"?per_page=100"] = rules
	m.remote["git/ref/heads/"+url.PathEscape(branch)] = practiceBranchRef(branch, head)
	facts := m.remote["pr"].(map[string]any)
	facts["isDraft"], facts["headRefName"] = true, branch
	workflow := m.remote["actions/runs/23"].(map[string]any)
	workflow["head_branch"] = branch
	workflow["pull_requests"].([]any)[0].(map[string]any)["head"] = map[string]any{"ref": branch, "sha": head}
	prefix := "actions/runs?head_sha=" + head + "&per_page=100&page=1&branch="
	m.remote[prefix+url.QueryEscape(branch)+"&event=pull_request"] = m.remote[prefix+"task&event=pull_request"]
	delete(m.remote, prefix+"task&event=pull_request")
	return pr.URL
}

func TestPreApprovalRehearsalLandingCIRegistration(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	head, base := recordEpicHistoryMerge(t, m), m.request.Base
	pr := landingRemote(t, m, head, base)
	o := reviewRunOptions(m.f, m.epic)
	collect := func() (epiclanding.Evidence, error) {
		return epicwork.CollectLanding(context.Background(), o, m.request.Target.RunID, head, base, pr, m.runner(t))
	}
	checkPath := "commits/" + head + "/check-runs?filter=all&per_page=100"
	workflowPath := "actions/runs?head_sha=" + head + "&per_page=100&page=1&branch=" + url.QueryEscape(m.request.Target.Branch) + "&event=pull_request"
	greenChecks, greenWorkflow := m.remote[checkPath], m.remote[workflowPath]
	statusPath := "commits/" + head + "/status?per_page=100"
	setStatuses := func(statuses ...map[string]any) {
		m.remote[statusPath] = []any{map[string]any{"sha": head, "total_count": len(statuses), "statuses": statuses}}
	}
	external := map[string]any{"context": "external", "state": "pending"}
	setStatuses([]map[string]any{}...)
	checks := greenChecks.([]any)[0].(map[string]any)["check_runs"].([]map[string]any)
	workflow := m.remote["actions/runs/23"].(map[string]any)
	before := startEventCount(t, m.f.workspace)
	assertWaiting := func() {
		t.Helper()
		plan, err := collect()
		if err != nil || plan.State != "waiting-ci" || plan.CICurrent || plan.Binding == nil || plan.Binding.Head != head || plan.Binding.Base != base ||
			len(plan.Records) != 1 || plan.Records[0].Check == nil || !plan.Records[0].Current || len(plan.MissingChecks) != 0 || startEventCount(t, m.f.workspace) != before+1 {
			t.Fatalf("unregistered CI should wait with only the local check recorded: %+v %v", plan, err)
		}
	}
	// The draft exists before GitHub creates its workflow and check runs.
	m.remote[checkPath] = practiceCollection("check_runs", []map[string]any{})
	m.remote[workflowPath] = map[string]any{"total_count": 0, "runs": []any{}}
	assertWaiting()

	// Registration can be partial even after the workflow starts.
	m.remote[workflowPath] = greenWorkflow
	workflow["status"], workflow["conclusion"] = "in_progress", ""
	m.remote[checkPath] = practiceCollection("check_runs", checks[:1])
	assertWaiting()

	assertRefused := func(want string) {
		t.Helper()
		plan, err := collect()
		if err == nil || !strings.Contains(err.Error(), want) || plan.CICurrent || startEventCount(t, m.f.workspace) != before+1 {
			t.Fatalf("expected refusal %q without a CI receipt: %+v %v", want, plan, err)
		}
	}
	// Trusted Actions failures on the draft can precede workflow
	// completion. Malformed identities and unrelated failures still refuse.
	checks[0]["conclusion"] = "failure"
	assertWaiting()
	checks[0]["head_sha"] = base
	assertRefused("invalid check run identity")
	checks[0]["head_sha"] = head
	checks[0]["app"] = map[string]any{"id": 1}
	assertRefused("GitHub check checks: failure")
	checks[0]["app"] = map[string]any{"id": 15368}
	checks[0]["conclusion"] = "unknown"
	assertRefused("GitHub check checks: unknown")
	checks[0]["conclusion"] = "failure"
	checks[1]["name"], checks[1]["conclusion"] = "external", "failure"
	m.remote[checkPath] = practiceCollection("check_runs", checks[:2])
	assertRefused("GitHub check external: failure")
	checks[1]["name"], checks[1]["conclusion"] = "tests (0)", "success"
	m.remote[checkPath] = practiceCollection("check_runs", checks[:1])
	checks[0]["conclusion"] = "success"
	checks[0]["app"] = map[string]any{"id": 1}
	assertRefused("missing successful GitHub Actions check checks")
	checks[0]["app"] = map[string]any{"id": 15368}

	// Pending statuses may settle later, but must not hide malformed or
	// terminal results from the same observation. Keep the registration
	// cases above independent of this source of waiting.
	for _, status := range []map[string]any{
		{"context": "external", "state": "success"}, // duplicate context
		{"context": "", "state": "pending"},
		{"context": "other", "state": "failure"},
		{"context": "other", "state": "error"},
		{"context": "other", "state": "unknown"},
	} {
		setStatuses(external, status)
		assertRefused("lacks a unique successful result")
	}
	setStatuses(external)
	external["state"] = "expected"
	assertWaiting()

	// A completed workflow is decisive, even with missing head checks.
	setStatuses([]map[string]any{}...)
	workflow["status"], workflow["conclusion"] = "completed", "failure"
	assertRefused("no successful completion")
	workflow["conclusion"] = "success"
	assertRefused("missing successful GitHub Actions check quality")
	m.remote[checkPath] = greenChecks
	// An external status can still be unsettled after Actions completes.
	setStatuses(external)
	for _, state := range []string{"pending", "expected"} {
		external["state"] = state
		assertWaiting()
	}
	external["state"] = "success"
	jobs := m.jobs()
	m.remote[practiceAttemptJobs] = practiceCollection("jobs", jobs[1:])
	assertRefused("CI attempt lacks job checks")
	m.remote[practiceAttemptJobs] = practiceCollection("jobs", jobs)

	plan, err := collect()
	if err != nil || !plan.CICurrent || len(plan.Records) != 2 || startEventCount(t, m.f.workspace) != before+2 {
		t.Fatalf("successful CI should produce one receipt on retry: %+v %v", plan, err)
	}
	ci := plan.Records[1]
	if !ci.Current || ci.Binding.Head != head || ci.Binding.Base != base || ci.CI == nil || ci.CI.PR != pr || ci.CI.Result.RunID != 23 || ci.CI.Result.Tree != m.tree || m.remote["pr"].(map[string]any)["isDraft"] != true {
		t.Fatalf("successful CI should belong to the same draft and endpoints: %+v", ci)
	}
}

func TestPreApprovalRehearsalLandingChecksCIAndCurrency(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, func(f *statusFixture, epic, _ string) {
		commitPlanDocument(t, f, ".gitignore", "landing-proof.txt\n")
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Check the combined epic", "--verifier", "check:unit", "--actor", "human:mark", "--idempotency-key", "landing-check"), "epic.validation.add")
	}, func(raw string) string {
		return strings.Replace(raw, "run = ['true']", "run = ['sh','-c','git rev-parse HEAD | tee landing-proof.txt']\nartifacts = ['landing-proof.txt']", 1)
	})
	head, base := recordEpicHistoryMerge(t, m), m.request.Base
	pr := landingRemote(t, m, head, base)
	o := reviewRunOptions(m.f, m.epic)
	runID := m.request.Target.RunID
	collect := func() (epiclanding.Evidence, error) {
		return epicwork.CollectLanding(context.Background(), o, runID, head, base, pr, m.runner(t))
	}
	before := startEventCount(t, m.f.workspace)
	for _, tips := range []struct{ head, base string }{
		{m.request.Head, base}, // stale caller head
		{head, m.request.Head}, // stale caller base
	} {
		result := runEpicLoopCommand(m, newEpicLandingCommand(m.runner(t)), m.epic, runID,
			"--actor", "agent:loop", "--pr", pr, "--head", tips.head, "--base", tips.base)
		if result.err == nil || !strings.Contains(result.stderr, "landing draft requires the current epic and default branch tips") ||
			startEventCount(t, m.f.workspace) != before {
			t.Fatalf("stale caller endpoints %+v admitted: %+v", tips, result)
		}
	}
	facts := m.remote["pr"].(map[string]any)
	for _, mismatch := range []struct {
		field string
		value any
	}{{"isDraft", false}, {"headRefName", "task"}, {"headRefOid", m.request.Head}, {"baseRefOid", m.request.Head}, {"isCrossRepository", true}} {
		old := facts[mismatch.field]
		facts[mismatch.field] = mismatch.value
		if _, err := collect(); err == nil || startEventCount(t, m.f.workspace) != before {
			t.Fatalf("landing accepted wrong %s: %v", mismatch.field, err)
		}
		facts[mismatch.field] = old
	}
	workflow := m.remote["actions/runs/23"].(map[string]any)
	workflow["status"], workflow["conclusion"] = "in_progress", ""
	waiting, err := collect()
	if err != nil || waiting.State != "waiting-ci" || waiting.CICurrent || len(waiting.Records) != 1 || len(waiting.MissingChecks) != 0 {
		t.Fatalf("waiting CI lost exact-head local check: %+v %v", waiting, err)
	}
	local := waiting.Records[0]
	if !local.Current || !local.Check.Result.Counts || local.Binding.Head != head || local.Check.Result.Tree.Head != head || strings.TrimSpace(local.Check.Result.OutputExcerpt) != head {
		t.Fatalf("check ran on another checkout: %+v", local)
	}
	workflow["status"], workflow["conclusion"] = "completed", "success"
	tested := m.remote["git/commits/"+practiceTestedCommit].(map[string]any)
	tested["tree"] = strings.Repeat("e", 40)
	if _, err := collect(); err == nil || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("wrong tested tree recorded as landing CI: %v", err)
	}
	tested["tree"] = m.tree
	args := []string{m.epic, runID, "--actor", "agent:loop", "--pr", pr, "--head", head, "--base", base}
	receipt, _ := lifecycleResult(t, runEpicLoopCommand(m, newEpicLandingCommand(m.runner(t)), args...), "merge.epic-landing")
	if receipt["ci_current"] != true {
		t.Fatalf("successful draft CI not recorded: %v", receipt)
	}
	o.IdempotencyKey = "landing-verify"
	verified, err := epicwork.Verify(context.Background(), o)
	if err != nil || len(verified.Checks) != 1 || verified.Checks[0].Commit != head || verified.Checks[0].Outcome != "passed" {
		t.Fatalf("check validation failed at epic head: %+v %v", verified, err)
	}
	o.Actor, o.ValidationID, o.Reason, o.IdempotencyKey = "human:mark", "V1", "Reviewed the combined result", "landing-pass"
	if _, err := epicwork.Pass(o); err != nil {
		t.Fatal(err)
	}
	o.Actor = "agent:loop"
	complete, err := collect()
	if err != nil || complete.State != "complete" || !complete.CICurrent || len(complete.Records) != 2 || len(complete.MissingValidations) != 0 {
		t.Fatalf("current evidence incomplete after collecting all receipts: %+v %v", complete, err)
	}
	ci := complete.Records[1]
	if ci.Binding.Head != head || ci.CI.PR != pr || ci.CI.Result.RunID != 23 || ci.CI.Result.Attempt != 1 || ci.CI.Result.Tree != m.tree {
		t.Fatalf("CI receipt lost tested identity: %+v", ci)
	}
	assertLandingValidationDisplay(t, m, verified.Checks[0], "current")
	assertLandingAdmission(t, m, complete)
	assertLandingRecovery(t, m, complete)
	artifact := complete.Records[0].Check.Result.Artifacts
	if len(artifact) != 1 {
		t.Fatalf("landing check did not keep its proof: %+v", artifact)
	}
	proof := filepath.Join(config.LedgerDir(m.f.workspace), "artifacts", strings.TrimPrefix(artifact[0].Digest, "sha256:"))
	if err := os.Remove(proof); err != nil {
		t.Fatal(err)
	}
	missing, err := epicwork.LandingPlan(o, runID)
	if err != nil || !reflect.DeepEqual(missing.MissingChecks, []string{"unit"}) ||
		!reflect.DeepEqual(missing.MissingValidations, []epiclanding.ValidationNeed{{ID: "V2", Verifier: "check:unit", State: "stale"}}) {
		t.Fatalf("missing retained proof still counted: %+v %v", missing, err)
	}
	complete, err = collect()
	if err != nil || complete.State != "complete" || len(complete.Records) != 3 {
		t.Fatalf("new check did not restore its proof: %+v %v", complete, err)
	}
	newHead := advanceLandingTestMain(t, m, head, base)
	fresh, err := epicwork.LandingPlan(o, runID)
	if err != nil || fresh.Binding == nil || fresh.Binding.Head != newHead || fresh.Binding.Tree != complete.Binding.Tree ||
		fresh.State != "collect" || fresh.CICurrent || !reflect.DeepEqual(fresh.MissingChecks, []string{"unit"}) ||
		!reflect.DeepEqual(fresh.MissingValidations, []epiclanding.ValidationNeed{
			{ID: "V1", Verifier: "review:code", State: "stale"}, {ID: "V2", Verifier: "check:unit", State: "stale"},
		}) {
		t.Fatalf("same-tree new commit inherited old landing evidence: %+v %v", fresh, err)
	}
	for _, old := range fresh.Records {
		if old.Current {
			t.Fatalf("old receipt still current: %+v", old)
		}
	}
	report, _ := lifecycleResult(t, m.f.run("--json", "epic", "report", m.epic), "epic.report")
	reportFact(t, report, "CHECKS BY COMMIT", "", "counting passes needed", "unit", newHead)
	reportFact(t, report, "CI BY COMMIT", "", "draft CI evidence needed", newHead)
	reportFact(t, report, "VALIDATIONS", "", "V1", "stale", head)
	reportFact(t, report, "VALIDATIONS", "", "V2", "stale", head)
	assertLandingValidationDisplay(t, m, verified.Checks[0], "stale")
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
}

// The same validation receipt must have consistent currency in both readers.
func assertLandingValidationDisplay(t *testing.T, m *epicPermitFixture, pass epicplan.Pass, state string) {
	t.Helper()
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", m.epic), "issue.show")
	validation := shown["validations"].([]any)[1].(map[string]any)
	if validation["id"] != pass.ValidationID || validation["state"] != state ||
		validation["pass"].(map[string]any)["id"] != pass.ID || validation["pass"].(map[string]any)["commit"] != pass.Commit {
		t.Errorf("show must display %s %s at %s: %v", pass.ValidationID, state, pass.Commit, validation)
	}
	output := m.f.run("show", m.epic)
	if output.err != nil || !strings.Contains(output.stdout, pass.ValidationID+"  ["+state+"]") {
		t.Errorf("text show must display %s [%s]: %+v", pass.ValidationID, state, output)
	}
	report, _ := lifecycleResult(t, m.f.run("--json", "epic", "report", m.epic), "epic.report")
	reportFact(t, report, "CHECKS BY COMMIT", "", pass.ValidationID, pass.ID, pass.Commit, "whole epic · "+state)
}

// Bring a new main commit with exactly the same tree into the epic through
// the ordinary, recorded clean-update route.
func advanceLandingTestMain(t *testing.T, m *epicPermitFixture, head, base string) string {
	t.Helper()
	identityGit(t, m.f.workspace, "checkout", "--detach", base)
	identityGit(t, m.f.workspace, "commit", "--allow-empty", "-qm", "New main commit with the same tree")
	main := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	tree := m.tree
	merged := mergeLandingTestMain(t, m, head, main)
	if m.tree != tree {
		t.Fatalf("same-tree update changed the tree: %s -> %s", tree, m.tree)
	}
	return merged
}

func mergeLandingTestMain(t *testing.T, m *epicPermitFixture, head, main string) string {
	t.Helper()
	ctx := context.Background()
	setHistoricalMain(t, m, main)
	before := startEventCount(t, m.f.workspace)
	landing, err := epicwork.LandingPlan(reviewRunOptions(m.f, m.epic), m.request.Target.RunID)
	if err != nil || landing.State != "not-due" || landing.Binding != nil || landing.CICurrent ||
		startEventCount(t, m.f.workspace) != before {
		t.Fatalf("landing must wait for the new default commit to enter the epic: %+v %v", landing, err)
	}
	plan, err := mergework.PlanEpicUpdate(ctx, m.options, m.epic, m.request.Target.RunID, mergework.UpdateRequest{}, m.runner(t))
	if err != nil || plan.State != "clean" || plan.Update.Base != head || plan.Update.Main.Commit != main {
		t.Fatalf("clean update: %+v %v", plan, err)
	}
	m.tree = plan.Update.Tree
	proposal := practiceHistoryCommit(t, m, m.tree, "Bring main in", head, main)
	m.request.Base, m.request.Head, m.request.HandoffID = head, proposal, ""
	m.request.PR = "https://github.com/example/practice/pull/64"
	m.facts = doneeval.GitHubFacts{PR: &github.PullRequest{Number: 64, URL: m.request.PR, State: "OPEN", HeadSHA: proposal, BaseSHA: head, BaseRef: m.request.Target.Branch}}
	m.remote = m.greenResponses(t)
	m.greenDefault(t, main)
	m.options.TaskID = m.epic
	attempt, err := mergework.RecordCleanEpicUpdate(ctx, m.options, m.request, "", m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	merged := practiceHistoryCommit(t, m, m.tree, "Merge update PR", head, proposal)
	m.mergedResponse(attempt)
	m.remote["pr"].(map[string]any)["mergeCommit"] = map[string]any{"oid": merged}
	m.remote["git/commits/"+merged] = map[string]any{"sha": merged, "tree": m.tree, "parents": []string{head, proposal}}
	m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, merged)
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic {
		t.Fatalf("update observation: %+v %v", observed, err)
	}
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/"+m.request.Target.Branch, merged)
	return merged
}

func assertLandingRecovery(t *testing.T, m *epicPermitFixture, want epiclanding.Evidence) {
	t.Helper()
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	o := reviewRunOptions(m.f, m.epic)
	actual, err := epicwork.LandingPlan(o, want.Binding.RunID)
	if err != nil || !reflect.DeepEqual(actual, want) {
		t.Fatalf("rebuild changed landing evidence: %+v %v", actual, err)
	}
	archive := filepath.Join(t.TempDir(), "landing-evidence.zip")
	lifecycleResult(t, m.f.run("--json", "export", "create", archive), "export.create")
	imported := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported, "--json", "export", "import", archive, "--repository", imported, "--idempotency-key", "landing-import"), "export.import")
	backup := newBackupFixture(t)
	backup.setTarget(backup.target)
	decodeBackupSuccess(t, backup.backup(m.f.workspace, "--json"))
	project, err := config.ReadProjectIdentity(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	restored := backup.restoreWorkspace(project)
	decodeRestoreSuccess(t, backup.restore(restored, "--json"))
	for _, root := range []string{imported, restored} {
		q, err := reviewwork.OpenProjection(root)
		if err != nil {
			t.Fatal(err)
		}
		got, err := epiclanding.ReadRecords(q, want.Binding.RunID)
		views, viewsErr := epicplan.Views(q, m.epic)
		_ = q.Close()
		if err != nil || len(got) != len(want.Records) || viewsErr != nil || len(views) != 2 {
			t.Fatalf("offline recovery lost evidence: %+v %+v %v %v", got, views, err, viewsErr)
		}
		for _, v := range views {
			if v.Pass == nil || v.Pass.Landing == nil || *v.Pass.Landing != *want.Binding || v.State != "stale" {
				t.Fatalf("offline recovery lost or counted validation evidence: %+v", v)
			}
		}
		for i, record := range want.Records {
			if !reflect.DeepEqual(got[i].Record, record.Record) || got[i].Current {
				t.Fatalf("recovery changed receipt %s", record.ID)
			}
			if record.Check != nil {
				for _, a := range record.Check.Result.Artifacts {
					proof := filepath.Join(config.LedgerDir(root), "artifacts", strings.TrimPrefix(a.Digest, "sha256:"))
					if data, err := os.ReadFile(proof); err != nil || strings.TrimSpace(string(data)) != want.Binding.Head {
						t.Fatalf("recovery lost landing check proof: %q %v", data, err)
					}
				}
			}
		}
	}
}

func TestPreApprovalRehearsalLandingCheckCommitChange(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, func(f *statusFixture, epic, _ string) {
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Check the combined epic", "--verifier", "check:unit", "--actor", "human:mark", "--idempotency-key", "landing-check"), "epic.validation.add")
	}, func(raw string) string {
		// The task check runs before the merge. Only the whole-epic check
		// moves HEAD to a different commit with exactly the same tree.
		command := `if [ "$(git rev-list --parents -n 1 HEAD | wc -w)" -eq 3 ]; then git -c user.name=fid -c user.email=fid@example.test commit --allow-empty -qm moved; fi`
		return strings.Replace(raw, "run = ['true']", "run = ['sh','-c','"+command+"']", 1)
	})
	head := recordEpicHistoryMerge(t, m)
	pr := landingRemote(t, m, head, m.request.Base)
	plan, err := epicwork.CollectLanding(context.Background(), reviewRunOptions(m.f, m.epic), m.request.Target.RunID, head, m.request.Base, pr, m.runner(t))
	if err != nil || !plan.CICurrent || !reflect.DeepEqual(plan.MissingChecks, []string{"unit"}) || len(plan.Records) != 2 {
		t.Fatalf("check that moved HEAD should require another pass: %+v %v", plan, err)
	}
	c := plan.Records[0].Check
	if c.Result.Outcome != "passed" || c.Result.Counts || c.Result.Tree.Head == head || c.Result.Tree.Tree != m.tree ||
		!reflect.DeepEqual(c.Result.Reasons, []string{"landing-commit-changed"}) {
		t.Fatalf("same-tree commit change was counted: %+v", c)
	}
	o := reviewRunOptions(m.f, m.epic)
	o.IdempotencyKey = "verify-mutating-check"
	verified, err := epicwork.Verify(context.Background(), o)
	if err != nil || len(verified.Checks) != 1 || verified.Checks[0].Outcome != "failed" ||
		verified.Checks[0].Commit != head || verified.Checks[0].Check.Counts ||
		!reflect.DeepEqual(verified.Checks[0].Check.Reasons, []string{"landing-commit-changed"}) {
		t.Fatalf("validation counted a same-tree change of HEAD: %+v %v", verified, err)
	}
}

func assertLandingAdmission(t *testing.T, m *epicPermitFixture, evidence epiclanding.Evidence) {
	t.Helper()
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	for _, recorded := range evidence.Records {
		makeEvent := func(change func(*epiclanding.Record)) journal.Event {
			t.Helper()
			r := recorded.Record
			r.ID += "-probe"
			if r.Check != nil {
				check := *r.Check
				r.Check = &check
			}
			if r.CI != nil {
				ci := *r.CI
				r.CI = &ci
			}
			change(&r)
			fx, err := journal.EpicLandingEvidenceEffect(r)
			if err != nil {
				t.Fatal(err)
			}
			at, err := time.Parse(time.RFC3339, r.At)
			if err != nil {
				t.Fatal(err)
			}
			return journal.Event{EventSchema: journal.EventSchemaV2, EventType: journal.EpicLandingEvidenceFamily, CommandName: journal.EpicLandingEvidenceFamily,
				Aggregate: journal.Aggregate{Type: "epic-landing-evidence", ID: r.ID, Sequence: 1}, OccurredAt: at,
				ActorV2: journal.EventActor{ActorType: "agent", ActorID: "loop", Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"}, Effects: []journal.Effect{fx}}
		}
		if err := journal.DryRunProjectEvent(q, makeEvent(func(*epiclanding.Record) {})); err != nil {
			t.Fatalf("valid event refused: %v", err)
		}
		changes := map[string]func(*epiclanding.Record){
			"unaccounted head": func(r *epiclanding.Record) { r.Binding.Head = m.request.Head },
			"wrong approval":   func(r *epiclanding.Record) { r.Binding.ApprovalID = "EPR-other" },
			"wrong actor":      func(r *epiclanding.Record) { r.Actor = "agent:other" },
			"wrong tree":       func(r *epiclanding.Record) { r.Binding.Tree = strings.Repeat("d", 40) },
		}
		if recorded.Check != nil {
			changes["failed exit"] = func(r *epiclanding.Record) { code := 1; r.Check.Result.ExitCode = &code }
			changes["wrong end commit"] = func(r *epiclanding.Record) { r.Check.Result.Tree.Head = m.request.Head }
			changes["dirty tree yet counted"] = func(r *epiclanding.Record) {
				digest := "sha256:" + strings.Repeat("e", 64)
				r.Check.Result.Tree.Dirty = true
				r.Check.Result.Tree.DirtyDigest = &digest
				r.Check.Result.Reasons = []string{"tree-changed"}
			}
		} else {
			changes["missing review requirements"] = func(r *epiclanding.Record) { r.Requirements = nil }
			changes["wrong review policy snapshot"] = func(r *epiclanding.Record) {
				requirements := *r.Requirements
				requirements.PolicySnapshot++
				r.Requirements = &requirements
			}
			changes["wrong review policy digest"] = func(r *epiclanding.Record) {
				requirements := *r.Requirements
				requirements.PolicyDigest = "sha256:" + strings.Repeat("a", 64)
				r.Requirements = &requirements
			}
			changes["untrusted CI tree"] = func(r *epiclanding.Record) { r.CI.Result.Tree = strings.Repeat("d", 40) }
			changes["missing job"] = func(r *epiclanding.Record) { r.CI.Result.CheckIDs = r.CI.Result.CheckIDs[:5] }
			changes["failed default CI"] = func(r *epiclanding.Record) {
				r.CI.DefaultCI = []github.WorkflowRun{r.CI.DefaultCI[0]}
				r.CI.DefaultCI[0].Conclusion = "failure"
			}
		}
		// A well-formed additional artifact row is inadmissible when the
		// receipt has no reference to it, even if all its evidence is valid.
		unrelated := makeEvent(func(*epiclanding.Record) {})
		artifact := journal.Effect{Op: "insert", Table: "referenced_artifacts", PK: map[string]any{"id": "ART-a1b2c3"},
			Values: map[string]any{"digest": "sha256:" + strings.Repeat("c", 64), "media_type": "text/plain", "size_bytes": int64(1),
				"retention_class": "evidence", "availability": "available", "location_policy": "content-addressed", "created_at": recorded.At, "expires_at": nil}}
		unrelated.Effects = append([]journal.Effect{artifact}, unrelated.Effects...)
		if err := journal.DryRunProjectEvent(q, unrelated); err == nil || !strings.Contains(err.Error(), "landing evidence cannot change unrelated artifacts") {
			t.Errorf("journal did not refuse unrelated artifact: %v", err)
		}
		for name, change := range changes {
			if err := journal.DryRunProjectEvent(q, makeEvent(change)); err == nil {
				t.Errorf("journal admitted landing event with %s", name)
			}
		}
	}
}
