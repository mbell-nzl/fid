package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestEpicReportCheckChangesTree(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	path := filepath.Join(f.workspace, ".fid.toml")
	// The command exits zero but commits new content in whichever disposable
	// checkout fid runs it. Neither receipt may count for its starting tree.
	const command = `run = ['sh', '-c', 'printf changed > generated.txt && git add -- generated.txt && git -c user.name=fid-test -c user.email=fid@example.test -c commit.gpgsign=false commit -qm generated']`
	raw := strings.Replace(string(mustReadCommandFile(t, path)), "run = ['true']", command, 1)
	writeBackupTestFile(t, path, raw)
	base := policyCommit(t, f.workspace)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Check the original tree", "--verifier", "check:unit", "--actor", "human:mark", "--idempotency-key", "validation"), "epic.validation.add")
	verified, _ := lifecycleResult(t, f.run("--json", "epic", "validation", "verify", epic, "--actor", "agent:builder", "--idempotency-key", "verify"), "epic.validation.verify")
	attempt := verified["checks"].([]any)[0].(map[string]any)
	check := attempt["check"].(map[string]any)
	finished := check["tree"].(map[string]any)["head"].(string)
	if attempt["commit"] != base || finished == base || attempt["outcome"] != "failed" || check["outcome"] != "passed" || check["counts"] != false {
		t.Fatalf("fixture did not record a non-counting epic check: %v", attempt)
	}
	report := readEpicReport(t, f, epic, "epic-check")
	reportFact(t, report, "CHECKS BY COMMIT", "", attempt["id"].(string), base, "failed", "receipt counts: false", "check outcome: passed", "finished at "+finished, "tree-changed")

	task := epicReportTask(t, f, epic, "Run a check that changes its tree")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "AGENTS.md")
	failed := f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check")
	assertJSONFailureCode(t, failed.stderr, "check.execute", "check-not-qualified")
	finished = strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	if finished == head {
		t.Fatal("fixture check did not move the task's head")
	}
	report = readEpicReport(t, f, epic, "task-check")
	reportFact(t, report, "CHECKS BY COMMIT", task, "unit", head, "passed", "receipt counts: false", "finished at "+finished, "tree-changed")
	reportFact(t, report, "CHECKS BY COMMIT", task, "check evidence missing (no hand-off recorded)")
}

func TestEpicReportCleanDefaultUpdate(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	path := filepath.Join(f.workspace, ".fid.toml")
	raw := strings.Replace(string(mustReadCommandFile(t, path)), "[lanes.standard]", "[lanes.standard]\nauto_merge = true", 1)
	raw += "\n[merge]\nrequired_github_checks = ['quality']\n"
	writeBackupTestFile(t, path, raw)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
	task := epicReportTask(t, f, epic, "Cleanly update the default base")
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--lane", "standard", "--actor", "human:mark", "--idempotency-key", "standard"), "issue.update")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	priorHead := reportCommit(t, f, "notes.md")
	reportCheckAndHandoff(t, f, task, hold)
	lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
	judge := judgeInput("MERGE")
	delete(judge, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, f, judge, "judge", "agent:sol-judge", task), "review.record")
	readEpicReport(t, f, epic, "ready")
	defaultCommit := moveConflictDefault(t, f, false)
	claimed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--epic", epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if claimed["kind"] != "rework" || claimed["rework"].(map[string]any)["cause"] != "default-behind" {
		t.Fatalf("expected clean default update: %v", claimed)
	}
	report := readEpicReport(t, f, epic, "default-behind")
	reportFact(t, report, "CONFLICTS", task, "default-behind", priorHead, defaultCommit)
	runGitForTest(t, f.workspace, "merge", "--no-edit", "origin/trunk")
	hold = claimed["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "updated-check"), "check.execute")
	reviewHandoffTask(t, f, "updated-handoff", task)
	report = readEpicReport(t, f, epic, "updated")
	reportFact(t, report, "REVIEWS", task, "judge · sealed · current for recorded hand-off")
	if strings.Contains(mustJSON(t, report), "judge evidence missing") {
		t.Fatal("clean update lost its current judge")
	}
	doneRemoteFixture(t, f, task)
	report = readEpicReport(t, f, epic, "merge-observed")
	reportFact(t, report, "REVIEWS", task, "judge · sealed · current for recorded hand-off")
	lifecycleResult(t, f.run("--json", "hold", task, "--actor", "human:mark", "--reason", "Inspect updated work", "--idempotency-key", "updated-hold"), "task.hold")
	report = readEpicReport(t, f, epic, "person-call")
	reportFact(t, report, "REVIEWS", task, "judge", "MERGE", priorHead, "current for recorded hand-off")
}
