package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestEpicValidationTimingDisplayedAndBound(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	const why = "Needs an installed build"
	for _, v := range []struct{ claim, key, reason string }{
		{"Read the result", "before", ""},
		{"Try the installation", "after", why},
	} {
		args := []string{"--json", "epic", "validation", "add", epic, "--claim", v.claim, "--verifier", "review:code", "--actor", "agent:builder", "--idempotency-key", v.key}
		if v.reason != "" {
			args = append(args, "--after-landing", v.reason)
		}
		result, _ := lifecycleResult(t, f.run(args...), "epic.validation.add")
		if got := result["validation"].(map[string]any)["after_landing"]; v.reason != "" && got != v.reason || v.reason == "" && got != nil {
			t.Fatalf("validation timing = %v, reason = %q", got, v.reason)
		}
	}
	approved := f.runWithEpicAnswer(epic+"\n", "--json", "epic", "approve", epic, "--actor", "human:mark", "--reason", "Approve timing", "--idempotency-key", "approve")
	assertValidationTimingText(t, approved.stderr, why)
	// Approval deliberately previews on stderr even in JSON mode.
	lifecycleResult(t, commandExecutionResult{stdout: approved.stdout, err: approved.err}, "epic.approve")
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if r := f.run("rebuild"); r.err != nil {
				t.Fatalf("rebuild = %#v", r)
			}
		}
		show := f.run("show", epic)
		if show.err != nil {
			t.Fatal(show.err)
		}
		assertValidationTimingText(t, show.stdout, why)
		shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
		approval := shown["epic_approval"].(map[string]any)
		validations := approval["binding"].(map[string]any)["snapshot"].(map[string]any)["validations"].([]any)
		if approval["state"] != "current" || validations[1].(map[string]any)["after_landing"] != why {
			t.Fatalf("approval = %v", approval)
		}
		if shown["validations"].([]any)[1].(map[string]any)["after_landing"] != why {
			t.Fatalf("validation reason lost: %v", shown)
		}
		report, _ := lifecycleResult(t, f.run("--json", "epic", "report", epic), "epic.report")
		reportFact(t, report, "VALIDATIONS", "", "V2", "after landing", why)
	}
}

func assertValidationTimingText(t *testing.T, got, why string) {
	t.Helper()
	flat := strings.Join(strings.Fields(got), " ")
	for _, want := range []string{"Read the result · review:code · before landing", "Try the installation · review:code · after landing · " + why} {
		if !strings.Contains(flat, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
}

func TestEpicValidationAfterLandingRequiresCompletedMerges(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	base := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "origin/trunk"))
	task := epicDoneChild(t, f, epic, "Install the change")
	other := epicDoneChild(t, f, epic, "Remaining work")
	for _, v := range []struct{ key, verifier, reason string }{
		{"before", "review:code", ""},
		{"review", "review:code", "Requires the installation"},
		{"check", "check:unit", "Requires the installation"},
	} {
		args := []string{"--json", "epic", "validation", "add", epic, "--claim", v.key, "--verifier", v.verifier, "--actor", "agent:builder", "--idempotency-key", v.key}
		if v.reason != "" {
			args = append(args, "--after-landing", v.reason)
		}
		lifecycleResult(t, f.run(args...), "epic.validation.add")
	}
	approveTestEpic(t, f, epic)
	pass := func(id, key string) commandExecutionResult {
		return f.runWithEpicTerminals("--json", "epic", "validation", "pass", epic, id, "--actor", "human:mark", "--reason", "Inspected installation", "--idempotency-key", key)
	}
	verify := func(key string) commandExecutionResult {
		return f.run("--json", "epic", "validation", "verify", epic, "--actor", "agent:builder", "--idempotency-key", key)
	}
	refused := func(result commandExecutionResult, why string) {
		t.Helper()
		if result.err == nil || !strings.Contains(result.stderr, why) {
			t.Fatalf("expected %q refusal, got %#v", why, result)
		}
	}
	// Ordinary validations retain the existing early person-pass route.
	lifecycleResult(t, pass("V1", "before-pass"), "epic.validation.pass")
	before := startEventCount(t, f.workspace)
	refused(pass("V2", "early"), "landing")
	refused(verify("early-check"), "open tasks")
	if startEventCount(t, f.workspace) != before {
		t.Fatal("pre-landing validation wrote evidence")
	}

	// Take over the first task explicitly so the second remains open.
	taken, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--reason", "Install first"), "task.takeover")
	hold := taken["hold_id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "start"), "task.start")
	landed := reportCommit(t, f, "notes.md")
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "check"), "check.execute")
	reviewHandoffTask(t, f, "handoff", task)
	lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
	facts := doneFacts(t, f, task)
	facts.PR.MergeCommit = landed
	ci := completedCI(*facts.PR)
	ci.Runs[0].Conclusion = "success"
	facts.CI = &ci
	lifecycleResult(t, runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher", "--idempotency-key", "finish"), "task.done")
	// A completed task's merge has been recorded, but the local tracking ref
	// is still at the earlier commit. First test the partially landed plan.
	if got := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "origin/trunk")); got != base {
		t.Fatalf("fixture default = %s, want %s", got, base)
	}
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", landed)
	before = startEventCount(t, f.workspace)
	refused(pass("V2", "partially-landed"), "landing")
	refused(verify("partially-landed-check"), "open tasks")
	if startEventCount(t, f.workspace) != before {
		t.Fatal("validation passed while another task was open")
	}
	lifecycleResult(t, f.run("--json", "issue", "transition", other, "--to", "cancelled", "--actor", "human:mark", "--reason", "No further delivery needed"), "issue.transition")
	// Simulate a worktree that has not fetched the landing yet. With no
	// open tasks, the missing ancestry alone must prevent either pass.
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
	before = startEventCount(t, f.workspace)
	refused(pass("V2", "unfetched"), "does not contain epic merge")
	refused(verify("unfetched-check"), "does not contain epic merge")
	if startEventCount(t, f.workspace) != before {
		t.Fatal("missing merge ancestry wrote evidence")
	}
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", landed)
	// A later default-branch commit that contains the landing also qualifies.
	evidenceCommit := commitPlanDocument(t, f, "later.md", "An unrelated later commit")
	lifecycleResult(t, pass("V2", "after-pass"), "epic.validation.pass")
	checked, _ := lifecycleResult(t, verify("after-check"), "epic.validation.verify")
	check := checked["checks"].([]any)[0].(map[string]any)
	if check["outcome"] != "passed" || check["commit"] != evidenceCommit || !reflect.DeepEqual(check["merges"], []any{landed}) {
		t.Fatalf("verification = %v", check)
	}
	assertEpicValidationCurrent(t, f, epic, "V2", "current", "current", evidenceCommit)
	assertEpicValidationCurrent(t, f, epic, "V3", "current", "current", evidenceCommit)

	// Changing the reason alone and then clearing the later timing each
	// supersede both the approval and the validation's evidence.
	for _, change := range []struct{ key, reason string }{
		{"different-reason", "Needs production traffic"},
		{"before-again", ""},
		{"later-again", "Requires an installed build"},
	} {
		args := []string{"--json", "epic", "validation", "update", epic, "V2", "--claim", "review", "--verifier", "review:code", "--actor", "agent:builder", "--idempotency-key", change.key}
		if change.reason != "" {
			args = append(args, "--after-landing", change.reason)
		}
		updated, _ := lifecycleResult(t, f.run(args...), "epic.validation.update")
		reason := updated["validation"].(map[string]any)["after_landing"]
		if change.reason != "" && reason != change.reason || change.reason == "" && reason != nil {
			t.Fatalf("updated timing = %v, want %q", reason, change.reason)
		}
		assertEpicValidationCurrent(t, f, epic, "V2", "stale", "stale", evidenceCommit)
		approveTestEpic(t, f, epic)
		lifecycleResult(t, pass("V2", change.key+"-pass"), "epic.validation.pass")
		assertEpicValidationCurrent(t, f, epic, "V2", "current", "current", evidenceCommit)
	}
	if r := f.run("rebuild"); r.err != nil {
		t.Fatalf("rebuild = %#v", r)
	}
	assertEpicValidationCurrent(t, f, epic, "V2", "current", "current", evidenceCommit)
	assertEpicValidationCurrent(t, f, epic, "V3", "current", "current", evidenceCommit)

	// Import the current archive into an independent repository and compare
	// every validation revision, result and person decision exactly.
	archive := filepath.Join(t.TempDir(), "timing.zip")
	runFIDCommand(t, f.workspace, "--json", "export", "create", archive)
	target := gittest.NewWorkspace(t)
	runFIDCommand(t, target, "--json", "export", "import", archive, "--repository", target, "--idempotency-key", "import-timing")
	imported := &statusFixture{t: t, workspace: target, clock: time.Now}
	for _, table := range []string{"epic_validation_changes", "epic_validation_results", "person_decisions"} {
		query := "SELECT * FROM " + table + " ORDER BY rowid"
		original, restored := f.run("sql", query), imported.run("sql", query)
		if original.err != nil || restored.err != nil || original.stdout != restored.stdout {
			t.Fatalf("%s differs after import: original=%#v imported=%#v", table, original, restored)
		}
	}
}

func assertEpicValidationCurrent(t *testing.T, f *statusFixture, epic, id, approvalState, state, commit string) {
	t.Helper()
	shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	if shown["epic_approval"].(map[string]any)["state"] != approvalState {
		t.Fatalf("approval = %v, want %s", shown["epic_approval"], approvalState)
	}
	for _, raw := range shown["validations"].([]any) {
		validation := raw.(map[string]any)
		if validation["id"] == id {
			if validation["state"] != state || validation["pass"].(map[string]any)["commit"] != commit {
				t.Fatalf("validation %s = %v, want %s at %s", id, validation, state, commit)
			}
			return
		}
	}
	t.Fatalf("validation %s missing", id)
}

func TestEpicValidationTimingReasonAndRetry(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	add := []string{"--json", "epic", "validation", "add", epic, "--claim", "Use the installed result", "--verifier", "review:code", "--actor", "agent:builder", "--idempotency-key", "add"}
	for _, blank := range []string{"", " \t\n "} {
		before := startEventCount(t, f.workspace)
		got := f.run(append(append([]string{}, add...), "--after-landing", blank)...)
		if got.err == nil || !strings.Contains(got.stderr, "requires a reason") || startEventCount(t, f.workspace) != before {
			t.Fatalf("blank reason = %#v", got)
		}
	}
	const reason = "Needs real usage"
	args := append(append([]string{}, add...), "--after-landing", reason)
	first := f.run(args...)
	lifecycleResult(t, first, "epic.validation.add")
	for _, changed := range [][]string{add, append(append([]string{}, add...), "--after-landing", "Needs installation")} {
		before := startEventCount(t, f.workspace)
		conflict := f.run(changed...)
		assertJSONFailureCode(t, conflict.stderr, "epic.validation.add", "idempotency-conflict")
		if !strings.Contains(conflict.stderr, "--after-landing") || startEventCount(t, f.workspace) != before {
			t.Fatalf("reason conflict = %#v", conflict)
		}
	}
	removed, _ := lifecycleResult(t, f.run("--json", "epic", "validation", "remove", epic, "V1", "--actor", "agent:builder", "--idempotency-key", "remove"), "epic.validation.remove")
	if removed["validation"].(map[string]any)["after_landing"] != reason {
		t.Fatalf("removed revision lost its reason: %v", removed)
	}
	if r := f.run("rebuild"); r.err != nil {
		t.Fatalf("rebuild = %#v", r)
	}
	report, _ := lifecycleResult(t, f.run("--json", "epic", "report", epic), "epic.report")
	reportFact(t, report, "PLAN CHANGES", "", "V1 · removed", "after landing", reason)
	before := startEventCount(t, f.workspace)
	if retry := f.run(args...); retry.err != nil || retry.stdout != first.stdout || startEventCount(t, f.workspace) != before {
		t.Fatalf("retry of old revision = %#v", retry)
	}
}

func TestEpicValidationAfterLandingRequiresWorkToHaveLanded(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	marker := filepath.Join(t.TempDir(), "later-check-ran")
	appendPolicy(t, f.workspace, "\n[checks.later]\nrun=['touch',"+strconv.Quote(marker)+"]\ntimeout='5s'\n")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Review the installed result", "--verifier", "review:code", "--after-landing", "Needs installation", "--actor", "agent:builder", "--idempotency-key", "review-pass"), "epic.validation.add")
	// The recipe and the check's side effect must only be consulted after
	// landing. A missing recipe is legitimate while work remains to do.
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Validate installed work", "--verifier", "human", "--recipe", "docs/later.md", "--after-landing", "Needs installation", "--actor", "agent:builder", "--idempotency-key", "human-pass"), "epic.validation.add")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Verify installed work", "--verifier", "check:later", "--after-landing", "Needs installation", "--actor", "agent:builder", "--idempotency-key", "check"), "epic.validation.add")
	for _, cancelled := range []bool{false, true} {
		if cancelled {
			child := epicDoneChild(t, f, epic, "Cancelled work")
			lifecycleResult(t, f.run("--json", "issue", "transition", child, "--to", "cancelled", "--actor", "human:mark", "--reason", "No delivery needed"), "issue.transition")
		}
		before := startEventCount(t, f.workspace)
		reviewPass := f.runWithEpicTerminals("--json", "epic", "validation", "pass", epic, "V1", "--actor", "human:mark", "--reason", "Inspected", "--idempotency-key", "review")
		humanPass := f.runWithEpicTerminals("--json", "epic", "validation", "pass", epic, "V2", "--actor", "human:mark", "--reason", "Inspected", "--idempotency-key", "pass")
		verify := f.run("--json", "epic", "validation", "verify", epic, "--actor", "agent:builder", "--idempotency-key", "verify")
		for _, result := range []commandExecutionResult{reviewPass, humanPass, verify} {
			if result.err == nil || !strings.Contains(result.stderr, "after landing") {
				t.Fatalf("expected landing refusal, got %#v", result)
			}
		}
		if startEventCount(t, f.workspace) != before {
			t.Fatal("refused validation wrote evidence")
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("later check executed before landing: %v", err)
		}
	}
}

func TestEpicValidationLegacyTimingUpgrade(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Inspect", "--verifier", "review:code", "--actor", "agent:builder", "--idempotency-key", "claim"), "epic.validation.add")
	approveTestEpic(t, f, epic)
	lifecycleResult(t, f.runWithEpicTerminals("--json", "epic", "validation", "pass", epic, "V1", "--actor", "human:mark", "--reason", "Inspected", "--idempotency-key", "pass"), "epic.validation.pass")
	before, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	journal := snapshotWorkspacePersistence(t, f.workspace).journalBytes()
	if bytes.Contains(journal, []byte("after_landing")) {
		t.Fatal("default timing changed historical record encoding")
	}
	// Simulate the previous projection and checkpoint. A read must rebuild
	// from the unchanged historical journal, including its approval digest.
	startSQL(t, f, `ALTER TABLE epic_validation_changes DROP COLUMN after_landing;
	UPDATE schema_migrations SET version=54;
	UPDATE projection_meta SET projection_schema_version=37`)
	after, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	for _, key := range []string{"epic_approval", "validations"} {
		if !reflect.DeepEqual(before[key], after[key]) {
			t.Fatalf("%s changed on upgrade: %v -> %v", key, before[key], after[key])
		}
	}
	if after["epic_approval"].(map[string]any)["state"] != "current" || after["validations"].([]any)[0].(map[string]any)["state"] != "current" {
		t.Fatalf("historical evidence lost currency: %v", after)
	}
	if !bytes.Equal(journal, snapshotWorkspacePersistence(t, f.workspace).journalBytes()) {
		t.Fatal("upgrade changed journal bytes")
	}
}
