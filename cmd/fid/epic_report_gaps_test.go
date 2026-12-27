package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestEpicReportReviewProfileGap(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	path := filepath.Join(f.workspace, ".fid.toml")
	raw := strings.Replace(string(mustReadCommandFile(t, path)), "test_adequacy = []", "test_adequacy = ['**/*.go']", 1)
	writeBackupTestFile(t, path, raw)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
	task := epicReportTask(t, f, epic, "Review profile changes with the waiver")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "main.go")
	reportCheckAndHandoff(t, f, task, hold)
	waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", "routine"))
	input := reviewInput()
	input["profiles"] = []string{"test-adequacy"}
	review, _ := lifecycleResult(t, recordReviewTask(t, f, input, "adequacy-only", "human:courier", task), "review.record")
	round := review["round"].(map[string]any)["id"].(string)
	before := readEpicReport(t, f, epic, "routine")
	reportFact(t, before, "REVIEWS", task, round, head, "test-adequacy", "current for recorded hand-off")
	if strings.Contains(mustJSON(t, before), "primary review profile code missing") {
		t.Fatal("code profile unexpectedly required under the Routine waiver")
	}
	waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", "standard"))
	after := readEpicReport(t, f, epic, "standard")
	reportFact(t, after, "REVIEWS", task, round, head, "test-adequacy", "current for recorded hand-off")
	reportFact(t, after, "REVIEWS", task, "primary review profile code missing for "+head)
	got := runDone(t, f, doneRunner(t, doneFacts(t, f, task), nil), "--json", "done", task, "--actor", "agent:finisher")
	assertJSONFailureCode(t, got.stderr, "task.done", "done-review-required")
	if !strings.Contains(got.stderr, "profile-missing") {
		t.Fatalf("completion did not identify the missing profile: %#v", got)
	}
}

func TestEpicReportHistoricalRequirements(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	path := filepath.Join(f.workspace, ".fid.toml")
	raw := strings.Replace(string(mustReadCommandFile(t, path)), "[lanes.assured]\nchecks = ['unit']", "[lanes.assured]\nchecks = []\nseparate_review = false", 1)
	writeBackupTestFile(t, path, raw)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
	task := epicReportTask(t, f, epic, "A manual change with no required checks")
	approveTestEpic(t, f, epic)
	claim, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--epic", epic, "--actor", "human:builder"), "next.claim")
	hold := claim["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "human:builder", "--idempotency-key", "start"), "task.start")
	head := reportCommit(t, f, "AGENTS.md")
	reviewHandoffTask(t, f, "handoff", task)
	review, _ := lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
	round := review["round"].(map[string]any)["id"].(string)
	report := readEpicReport(t, f, epic, "manual")
	reportFact(t, report, "CHECKS BY COMMIT", task, "No checks required by recorded hand-off at "+head)
	reportFact(t, report, "REVIEWS", task, "builder human:builder · manual")
	reportFact(t, report, "REVIEWS", task, round, "manual builder recorded")

	waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", "standard"))
	startSQL(t, f, `UPDATE review_rounds SET record_json=json_remove(record_json,'$.reviewer.model')`)
	startSQL(t, f, `UPDATE handoffs SET record_json=json_remove(record_json,'$.required_checks')`)
	report = readEpicReport(t, f, epic, "missing-check-list")
	reportFact(t, report, "REVIEWS", task, round, "reviewer model not known")
	reportFact(t, report, "CHECKS BY COMMIT", task, "required check evidence missing", head)
	reportFact(t, report, "CHECKS BY COMMIT", task, "unit", "counting pass missing for effective lane standard", head)

	// An incomplete historical snapshot may be missing configuration even
	// with a known hand-off and waiver. Each affected requirement is unknown.
	startSQL(t, f, `UPDATE policy_snapshots SET effective_json=json_set(effective_json,'$.test_adequacy_set',json('false'),'$.lanes.standard.checks_set',json('false'),'$.lanes.assured.checks_set',json('false'))`)
	startSQL(t, f, `UPDATE handoffs SET record_json=json_set(record_json,'$.required_checks',json('[]'))`)
	report = readEpicReport(t, f, epic, "missing-configuration")
	reportFact(t, report, "REVIEWS", task, "review requirements missing", "no configured test-adequacy paths")
	reportFact(t, report, "CHECKS BY COMMIT", task, "effective lane standard check requirements missing", "no checks set for standard")
	reportFact(t, report, "CHECKS BY COMMIT", task, "required check evidence missing", head)

	startSQL(t, f, `UPDATE handoffs SET record_json=json_remove(record_json,'$.changed_paths')`)
	report = readEpicReport(t, f, epic, "missing-paths")
	reportFact(t, report, "RULES CHANGED", task, "changed paths missing", head)
	reportFact(t, report, "CHECKS BY COMMIT", task, "effective lane standard check requirements missing", "hand-off policy or paths missing")

	startSQL(t, f, `UPDATE handoffs SET record_json=json_set(record_json,'$.changed_paths',json('["AGENTS.md"]'),'$.policy_snapshot',999999)`)
	report = readEpicReport(t, f, epic, "missing-frozen-policy")
	reportFact(t, report, "RULES CHANGED", task, "hand-off policy missing")
	reportFact(t, report, "REVIEWS", task, "review requirements missing (hand-off policy missing)")
	identityGit(t, f.workspace, "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	report = readEpicReport(t, f, epic, "both-policies-missing")
	reportFact(t, report, "RULES CHANGED", task, "Assured path classification missing")
}
