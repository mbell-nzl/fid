package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestEpicReportStaleReceiptsAndOlderAttribution(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "Reworked task")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	oldHead := reportCommit(t, f, "AGENTS.md")
	oldCheck := reportCheckAndHandoff(t, f, task, hold)
	waiver := waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", "standard"))["decision"].(map[string]any)
	review, _ := lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "changes", "human:courier", task), "review.record")
	round := review["round"].(map[string]any)
	finding := round["findings"].([]any)[0].(map[string]any)["id"].(string)
	hold = claimReportTask(t, f, epic, task)
	head := reportCommit(t, f, "new.txt")
	checked, _ := lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "second-check"), "check.execute")
	newCheck := checked["checks"].([]any)[0].(map[string]any)["id"].(string)
	reviewHandoffTask(t, f, "second-handoff", task)
	report := readEpicReport(t, f, epic)
	reportFact(t, report, "WAIVERS", task, waiver["decision_id"].(string), "stale", oldHead)
	reportFact(t, report, "REVIEWS", task, round["id"].(string), "stale", oldHead)
	reportFact(t, report, "REVIEWS", task, "primary review evidence missing", head)
	reportFact(t, report, "REVIEWS", task, "separate review evidence missing", head)
	reportFact(t, report, "OPEN FINDINGS", task, finding, "major")
	reportFact(t, report, "CHECKS BY COMMIT", task, oldCheck, oldHead, "passed")
	reportFact(t, report, "CHECKS BY COMMIT", task, newCheck, head, "passed")

	// Simulate records that predate builder model and hand-off fingerprint
	// attribution, and a hand-off with a missing result. The projection is
	// intentionally incomplete so these readers must expose the gaps.
	startSQL(t, f, `UPDATE holds SET model=''`)
	startSQL(t, f, `UPDATE handoffs SET record_json=json_remove(record_json,'$.judge_binding')`)
	startSQL(t, f, `DELETE FROM check_results WHERE check_id='`+newCheck+`'`)
	// Even without the recorded fingerprint, available local objects allow
	// an ordinary old hand-off to be compared.
	report = readEpicReport(t, f, epic)
	reportFact(t, report, "WAIVERS", task, waiver["decision_id"].(string), "stale")
	reportFact(t, report, "REVIEWS", task, "builder model not known")
	reportFact(t, report, "REVIEWS", task, round["id"].(string), "other-model attribution not known")
	reportFact(t, report, "CHECKS BY COMMIT", task, newCheck, head, "result missing")
	reportFact(t, report, "CHECKS BY COMMIT", task, "unit", "counting pass missing", head)
	removeReportCommit(t, f, head)
	report = readEpicReport(t, f, epic)
	reportFact(t, report, "WAIVERS", task, waiver["decision_id"].(string), "not known", "fingerprint missing")
	reportFact(t, report, "REVIEWS", task, round["id"].(string), "currency not known", "fingerprint missing")
	reportFact(t, report, "RULES CHANGED", task, "AGENTS.md", "Assured")
}

func removeReportCommit(t *testing.T, f *statusFixture, head string) {
	t.Helper()
	objects := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "--path-format=absolute", "--git-path", "objects"))
	if err := os.Remove(filepath.Join(objects, head[:2], head[2:])); err != nil {
		t.Fatal(err)
	}
}

func TestEpicReportCompletedOffline(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "Completed task")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "AGENTS.md")
	check := reportCheckAndHandoff(t, f, task, hold)
	waiver := waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", "standard"))["decision"].(map[string]any)
	lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	handoff := shown["handoff"].(map[string]any)["id"].(string)

	// Use an explicit remote observation with the existing stub adapter.
	remote := doneFacts(t, f, task)
	opts := mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, TaskID: task, Actor: "human:observer", Clock: time.Now}
	merge, err := mergework.RecordMerge(opts, handoff, *remote.PR, remote.HeadTree)
	if err != nil {
		t.Fatal(err)
	}
	report := readEpicReport(t, f, epic)
	reportFact(t, report, "CI BY COMMIT", task, "CI evidence missing on merge", merge.MergeCommit)
	remote.CI.Runs[0].Conclusion = "failure"
	if _, err := mergework.RecordCI(opts, merge.ID, remote.PR.BaseRepository, *remote.CI); err != nil {
		t.Fatal(err)
	}
	report = readEpicReport(t, f, epic)
	reportFact(t, report, "CI BY COMMIT", task, merge.MergeCommit, "attempt 1", "failure")
	remote.CI.Runs[0].Attempt = 2
	remote.CI.Runs[0].Conclusion = "success"
	completed, _ := lifecycleResult(t, runDone(t, f, doneRunner(t, remote, nil), "--json", "done", task, "--actor", "agent:finisher"), "task.done")

	// A completed task keeps its immutable evidence even after Git no longer
	// has the policy ref or the historical hand-off's commit.
	identityGit(t, f.workspace, "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	removeReportCommit(t, f, head)
	report = readEpicReport(t, f, epic)
	reportFact(t, report, "RULES CHANGED", "", "default-branch policy missing")
	reportFact(t, report, "RULES CHANGED", task, "AGENTS.md", "Assured under hand-off policy")
	reportFact(t, report, "WAIVERS", task, waiver["decision_id"].(string), "current")
	reportFact(t, report, "CHECKS BY COMMIT", task, head, check, "passed")
	reportFact(t, report, "CI BY COMMIT", task, merge.MergeCommit, "attempt 1", "failure", "ignored: superseded")
	reportFact(t, report, "CI BY COMMIT", task, merge.MergeCommit, "attempt 2", "success")
	// A partial historical projection can retain earlier evidence while
	// losing a receipt explicitly named by completion.
	receipt := completed["completion"].(map[string]any)["ci_result_ids"].([]any)[0].(string)
	startSQL(t, f, `DELETE FROM ci_results WHERE id='`+receipt+`'`)
	report = readEpicReport(t, f, epic)
	reportFact(t, report, "CI BY COMMIT", task, receipt, "completion CI receipt missing")
}

func TestEpicReportRulesUseCurrentAndFrozenPolicy(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	task := epicReportTask(t, f, epic, "Rules changed")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	reportCommit(t, f, "AGENTS.md", "checks/unit.sh", "ordinary.txt")
	reportCheckAndHandoff(t, f, task, hold)

	// Another task has changed which paths are Assured and which define the
	// check. The historical classification remains relevant to the epic.
	other := gittest.AddWorktree(t, f.workspace)
	identityGit(t, other, "checkout", "-q", "--detach", "origin/trunk")
	path := filepath.Join(other, ".fid.toml")
	raw := string(mustReadCommandFile(t, path))
	raw = strings.Replace(raw, "paths = ['AGENTS.md']", "paths = []", 1)
	raw = strings.Replace(raw, "defined_by = ['checks/**']", "defined_by = ['ordinary.txt']", 1)
	writeBackupTestFile(t, path, raw)
	newPolicy := policyCommit(t, other)
	identityGit(t, other, "update-ref", "refs/remotes/origin/trunk", newPolicy)
	report := readEpicReport(t, f, epic)
	reportFact(t, report, "RULES CHANGED", "", "Policy origin/trunk", newPolicy)
	reportFact(t, report, "RULES CHANGED", task, "AGENTS.md", "Assured under hand-off policy")
	reportFact(t, report, "RULES CHANGED", task, "checks/unit.sh", "Assured under hand-off policy", "check definition: unit")
	reportFact(t, report, "RULES CHANGED", task, "ordinary.txt", "Assured", "check definition: unit")
}

func TestEpicReportDelegatedAnswer(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	appendPolicy(t, f.workspace, "\n[actors]\norchestrators=['agent:orchestrator']\n")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
	task := epicReportTask(t, f, epic, "Work with an attributed answer")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	parked, _ := lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--waiting", "Which rule applies?", "--idempotency-key", "question"), "hold.park")
	answered, _ := lifecycleResult(t, f.run("--json", "answer", task, "Use the agreed rule.", "--actor", "agent:orchestrator", "--idempotency-key", "answer"), "task.answer")
	// Both the installed projection and private replay must attribute the
	// delegated answer to its recorded actor, without legacy uncertainty.
	for _, replay := range []bool{false, true} {
		if replay {
			if err := os.Remove(filepath.Join(config.LedgerDir(f.workspace), config.DatabaseFileName)); err != nil {
				t.Fatal(err)
			}
		}
		report := readEpicReport(t, f, epic)
		reportFact(t, report, "QUESTIONS", task, parked["question_id"].(string), answered["decision_id"].(string), "recorded answerer agent:orchestrator", "Use the agreed rule.")
		if raw := mustJSON(t, report); strings.Contains(raw, "actual answerer not known") {
			t.Fatalf("delegated actor attributed as legacy: %s", raw)
		}
	}
}
