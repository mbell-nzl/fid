package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestEpicReportTaskCheckAttempts(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	path := filepath.Join(f.workspace, ".fid.toml")
	raw := strings.Replace(string(mustReadCommandFile(t, path)), "run = ['true']", "run = ['test', '-f', 'ready.txt']", 1)
	writeBackupTestFile(t, path, raw)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
	task := epicReportTask(t, f, epic, "Retry a failed check")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	failedHead := reportCommit(t, f, "AGENTS.md")
	failed := f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "failed-check")
	assertJSONFailureCode(t, failed.stderr, "check.execute", "check-unsuccessful")
	var envelope map[string]any
	if err := json.Unmarshal([]byte(failed.stderr), &envelope); err != nil {
		t.Fatal(err)
	}
	details := requireObject(t, requireObject(t, envelope, "error"), "details")
	failedID := details["checks"].([]any)[0].(map[string]any)["id"].(string)
	passedHead := reportCommit(t, f, "ready.txt")
	passedID := reportCheckAndHandoff(t, f, task, hold)
	report := readEpicReport(t, f, epic, "retry")
	reportFact(t, report, "CHECKS BY COMMIT", task, "unit", failedID, failedHead, "failed", "receipt counts: false")
	reportFact(t, report, "CHECKS BY COMMIT", task, "unit", passedID, passedHead, "passed", "receipt counts: true")
}

func TestEpicReportEpicCheckAttempts(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	path := filepath.Join(f.workspace, ".fid.toml")
	raw := strings.Replace(string(mustReadCommandFile(t, path)), "run = ['true']", "run = ['test', '-f', 'ready.txt']", 1)
	writeBackupTestFile(t, path, raw)
	failedHead := policyCommit(t, f.workspace)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", failedHead)
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Verify the fixture", "--verifier", "check:unit", "--actor", "human:mark", "--idempotency-key", "add"), "epic.validation.add")
	verify := func(key, outcome, head string) string {
		t.Helper()
		result, _ := lifecycleResult(t, f.run("--json", "epic", "validation", "verify", epic, "--actor", "agent:builder", "--idempotency-key", key), "epic.validation.verify")
		check := result["checks"].([]any)[0].(map[string]any)
		if check["outcome"] != outcome || check["commit"] != head {
			t.Fatalf("validation result = %v, want %s at %s", check, outcome, head)
		}
		return check["id"].(string)
	}
	failedID := verify("failed-verify", "failed", failedHead)
	passedHead := reportCommit(t, f, "ready.txt")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", passedHead)
	passedID := verify("passed-verify", "passed", passedHead)
	assertHistory := func(report map[string]any, extra ...string) {
		t.Helper()
		reportFact(t, report, "CHECKS BY COMMIT", "", append([]string{"V1", "revision 1", "check:unit", failedID, failedHead, "failed", "receipt counts: false"}, extra...)...)
		reportFact(t, report, "CHECKS BY COMMIT", "", append([]string{"V1", "revision 1", "check:unit", passedID, passedHead, "passed", "receipt counts: true"}, extra...)...)
	}
	report := readEpicReport(t, f, epic, "retry")
	assertHistory(report)
	reportFact(t, report, "VALIDATIONS", "", "V1", "current", "check:unit", passedID)
	// Older partial evidence can identify a check attempt without its nested
	// check result. Preserve its receipt and report the missing detail.
	startSQL(t, f, `UPDATE epic_validation_results SET record_json=json_remove(record_json,'$.check') WHERE id='`+failedID+`'`)
	partial := readEpicReport(t, f, epic, "missing-check-result")
	reportFact(t, partial, "CHECKS BY COMMIT", "", failedID, failedHead, "check:unit", "check result missing")
	if got := f.run("rebuild"); got.err != nil {
		t.Fatalf("restore fixture from journal: %#v", got)
	}

	lifecycleResult(t, f.run("--json", "epic", "validation", "update", epic, "V1", "--claim", "Read the migration", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "update"), "epic.validation.update")
	report = readEpicReport(t, f, epic, "edited")
	assertHistory(report, "previous revision (active revision 2)")
	reportFact(t, report, "VALIDATIONS", "", "V1", "stale", "review:code", "evidence from previous revision 1", passedID)

	lifecycleResult(t, f.run("--json", "epic", "validation", "remove", epic, "V1", "--actor", "human:mark", "--idempotency-key", "remove"), "epic.validation.remove")
	report = readEpicReport(t, f, epic, "removed")
	assertHistory(report, "validation no longer active")
	reportFact(t, report, "VALIDATIONS", "", "No active validations", "history recorded")
	if err := os.Remove(filepath.Join(config.LedgerDir(f.workspace), config.DatabaseFileName)); err != nil {
		t.Fatal(err)
	}
	if replayed := readEpicReport(t, f, epic, "removed"); !reflect.DeepEqual(report, replayed) {
		t.Fatalf("replayed report differs from recorded report: %v", replayed)
	}
	approveTestEpic(t, f, epic)
	lifecycleResult(t, f.run("--json", "done", epic, "--actor", "human:mark", "--reason", "Closed the revised epic"), "task.done")
	report = readEpicReport(t, f, epic, "closed-epic")
	assertHistory(report, "validation no longer active")
	reportFact(t, report, "VALIDATIONS", "", "No active validations", "history recorded")
}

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
	report := readEpicReport(t, f, epic, "rework")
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
	report = readEpicReport(t, f, epic, "missing-result")
	reportFact(t, report, "WAIVERS", task, waiver["decision_id"].(string), "stale")
	reportFact(t, report, "REVIEWS", task, "builder model not known")
	reportFact(t, report, "REVIEWS", task, round["id"].(string), "other-model attribution not known")
	reportFact(t, report, "CHECKS BY COMMIT", task, newCheck, head, "result missing")
	reportFact(t, report, "CHECKS BY COMMIT", task, "unit", "counting pass missing", head)
	removeReportCommit(t, f, head)
	report = readEpicReport(t, f, epic, "missing-commit")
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

func TestEpicReportOfflineBinding(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		waive, review bool
	}{
		{name: "waiver-only", waive: true},
		{name: "review-only", review: true},
		{name: "reviewed-and-waived", waive: true, review: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic := epicReportFixture(t)
			path := filepath.Join(f.workspace, ".fid.toml")
			raw := strings.Replace(string(mustReadCommandFile(t, path)), "[lanes.standard]\nchecks = ['unit']", "[lanes.standard]\nchecks = ['smoke']", 1)
			raw += "\n[checks.smoke]\nrun=['true']\ntimeout='1m'\n"
			writeBackupTestFile(t, path, raw)
			base := policyCommit(t, f.workspace)
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
			task := epicReportTask(t, f, epic, "Offline hand-off")
			approveTestEpic(t, f, epic)
			hold := reportStart(t, f, epic, task)
			head := reportCommit(t, f, "AGENTS.md")
			check := reportCheckAndHandoff(t, f, task, hold)
			var waiverID, roundID string
			if tc.waive {
				waiver := waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", "standard"))["decision"].(map[string]any)
				waiverID = waiver["decision_id"].(string)
			}
			if tc.review {
				review, _ := lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
				roundID = review["round"].(map[string]any)["id"].(string)
			}
			// Legacy hand-offs recorded no comparison fingerprint themselves.
			startSQL(t, f, `UPDATE handoffs SET record_json=json_remove(record_json,'$.judge_binding')`)
			removeReportCommit(t, f, head)
			report := readEpicReport(t, f, epic, "offline")
			reportFact(t, report, "CHECKS BY COMMIT", task, check, head, "unit", "passed")
			if tc.waive {
				reportFact(t, report, "WAIVERS", task, waiverID, "current for recorded hand-off", head)
				reportFact(t, report, "CHECKS BY COMMIT", task, "smoke", "counting pass missing", "standard", head)
				if strings.Contains(mustJSON(t, report), "separate review evidence missing") {
					t.Fatal("waived hand-off reported a missing separate review")
				}
			}
			if tc.review {
				reportFact(t, report, "REVIEWS", task, roundID, head, "current for recorded hand-off")
				if strings.Contains(mustJSON(t, report), "primary review evidence missing") {
					t.Fatal("recorded primary review reported missing")
				}
			} else {
				reportFact(t, report, "REVIEWS", task, "primary review evidence missing", head)
			}

			// Sharing a head is insufficient when the recorded comparison's
			// base differs and Git cannot compute the new fingerprint.
			olderBase := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", base+"^"))
			startSQL(t, f, `UPDATE handoffs SET record_json=json_set(record_json,'$.base','`+olderBase+`')`)
			report = readEpicReport(t, f, epic, "different-base")
			if tc.waive {
				reportFact(t, report, "WAIVERS", task, waiverID, "not known", "fingerprint missing")
			}
			if tc.review {
				reportFact(t, report, "REVIEWS", task, roundID, "currency not known", "fingerprint missing")
			}
			reportFact(t, report, "REVIEWS", task, "primary review evidence missing", head)
			reportFact(t, report, "REVIEWS", task, "separate review evidence missing", head)
		})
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
	report := readEpicReport(t, f, epic, "merge-no-ci")
	reportFact(t, report, "CI BY COMMIT", task, "CI evidence missing on merge", merge.MergeCommit)
	remote.CI.Runs[0].Conclusion = "failure"
	if _, err := mergework.RecordCI(opts, merge.ID, remote.PR.BaseRepository, *remote.CI); err != nil {
		t.Fatal(err)
	}
	report = readEpicReport(t, f, epic, "failed-ci")
	reportFact(t, report, "CI BY COMMIT", task, merge.MergeCommit, "attempt 1", "failure")
	remote.CI.Runs[0].Attempt = 2
	remote.CI.Runs[0].Conclusion = "success"
	completed, _ := lifecycleResult(t, runDone(t, f, doneRunner(t, remote, nil), "--json", "done", task, "--actor", "agent:finisher"), "task.done")

	// A completed task keeps its immutable evidence even after Git no longer
	// has the policy ref or the historical hand-off's commit.
	identityGit(t, f.workspace, "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	removeReportCommit(t, f, head)
	report = readEpicReport(t, f, epic, "completed-offline")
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
	report = readEpicReport(t, f, epic, "missing-ci-receipt")
	reportFact(t, report, "CI BY COMMIT", task, receipt, "completion CI receipt missing")
	roundID := completed["completion"].(map[string]any)["round_ids"].([]any)[0].(string)
	startSQL(t, f, `DELETE FROM review_rounds WHERE id='`+roundID+`'`)
	report = readEpicReport(t, f, epic, "missing-review-receipt")
	reportFact(t, report, "REVIEWS", task, roundID, "completion review receipt", "missing")
	startSQL(t, f, `UPDATE completions SET record_json=json_set(record_json,'$.merge_id','MRG-00000000','$.handoff_id','HOF-00000000')`)
	report = readEpicReport(t, f, epic, "mismatched-completion")
	reportFact(t, report, "RULES CHANGED", task, "completion hand-off HOF-00000000 differs")
	reportFact(t, report, "CI BY COMMIT", task, "completion merge receipt MRG-00000000 missing")
	startSQL(t, f, `DELETE FROM completions`)
	report = readEpicReport(t, f, epic, "missing-completion")
	reportFact(t, report, "CI BY COMMIT", task, "completion receipt missing")
	reportFact(t, report, "CHECKS BY COMMIT", task, "effective lane standard check evidence missing (completion receipt missing)")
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
	raw += "\n[checks.smoke]\nrun=['true']\ntimeout='1m'\ndefined_by=['ordinary.txt']\n"
	writeBackupTestFile(t, path, raw)
	newPolicy := policyCommit(t, other)
	identityGit(t, other, "update-ref", "refs/remotes/origin/trunk", newPolicy)
	report := readEpicReport(t, f, epic, "changed-policy")
	reportFact(t, report, "RULES CHANGED", "", "Policy origin/trunk", newPolicy)
	reportFact(t, report, "RULES CHANGED", task, "AGENTS.md", "Assured under hand-off policy")
	reportFact(t, report, "RULES CHANGED", task, "checks/unit.sh", "Assured under hand-off policy", "check definition: unit")
	reportFact(t, report, "RULES CHANGED", task, "ordinary.txt", "Assured", "check definition: smoke, unit")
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
		report := readEpicReport(t, f, epic, "delegated")
		reportFact(t, report, "QUESTIONS", task, parked["question_id"].(string), answered["decision_id"].(string), "recorded answerer agent:orchestrator", "Use the agreed rule.")
		if raw := mustJSON(t, report); strings.Contains(raw, "actual answerer not known") {
			t.Fatalf("delegated actor attributed as legacy: %s", raw)
		}
	}
	hold = claimReportTask(t, f, epic, task)
	second, _ := lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--waiting", "A later question", "--idempotency-key", "later-question"), "hold.park")
	lifecycleResult(t, f.run("--json", "issue", "transition", task, "--to", "cancelled", "--reason", "No longer needed", "--actor", "human:mark"), "issue.transition")
	report := readEpicReport(t, f, epic, "cancelled-question")
	reportFact(t, report, "QUESTIONS", task, second["question_id"].(string), "answer missing (cancelled)")
	// A historical question may lack attribution even when cancellation is recorded.
	startSQL(t, f, `UPDATE questions SET asker='' WHERE id='`+second["question_id"].(string)+`'`)
	report = readEpicReport(t, f, epic, "unknown-asker")
	reportFact(t, report, "QUESTIONS", task, second["question_id"].(string), "not known", "A later question")
}

func TestEpicReportWaivedChecks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name               string
		complete, matching bool
	}{
		{name: "missing"},
		{name: "completed", complete: true},
		{name: "conditional-missing", matching: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic := epicReportFixture(t)
			path := filepath.Join(f.workspace, ".fid.toml")
			raw := string(mustReadCommandFile(t, path))
			raw = strings.Replace(raw, "[lanes.standard]\nchecks = ['unit']", "[lanes.standard]\nchecks = ['smoke', 'conditional']", 1)
			raw += "\n[checks.smoke]\nrun=['true']\ntimeout='1m'\n[checks.conditional]\nrun=['true']\ntimeout='1m'\nwhen_changed=['**/*.go']\n"
			writeBackupTestFile(t, path, raw)
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
			task := epicReportTask(t, f, epic, "Waived work")
			approveTestEpic(t, f, epic)
			hold := reportStart(t, f, epic, task)
			paths := []string{"AGENTS.md"}
			if tc.matching {
				paths = append(paths, "main.go")
			}
			head := reportCommit(t, f, paths...)
			var smoke string
			if tc.complete {
				checked, _ := lifecycleResult(t, f.run("--json", "check", "smoke", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "smoke"), "check.execute")
				smoke = checked["checks"].([]any)[0].(map[string]any)["id"].(string)
			}
			unit := reportCheckAndHandoff(t, f, task, hold)
			waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", "standard"))
			if tc.complete {
				lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
				facts := doneFacts(t, f, task)
				lifecycleResult(t, runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher"), "task.done")
			} else {
				// A later default-branch policy cannot erase a required check
				// from the frozen hand-off policy used by the waiver.
				other := gittest.AddWorktree(t, f.workspace)
				identityGit(t, other, "checkout", "-q", "--detach", "origin/trunk")
				writeBackupTestFile(t, filepath.Join(other, ".fid.toml"), strings.Replace(raw, "checks = ['smoke', 'conditional']", "checks = ['unit']", 1))
				identityGit(t, other, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, other))
			}
			report := readEpicReport(t, f, epic, "waiver")
			reportFact(t, report, "CHECKS BY COMMIT", task, unit, head, "unit", "passed")
			if tc.complete {
				reportFact(t, report, "CHECKS BY COMMIT", task, smoke, head, "smoke", "passed")
				if raw := mustJSON(t, report); strings.Contains(raw, "counting pass missing") {
					t.Fatalf("completed waiver has a false check gap: %s", raw)
				}
			} else {
				reportFact(t, report, "CHECKS BY COMMIT", task, "smoke", "counting pass missing", "standard", head)
			}
			if tc.matching {
				reportFact(t, report, "CHECKS BY COMMIT", task, "conditional · counting pass missing for effective lane standard at hand-off "+head)
			} else if raw := mustJSON(t, report); strings.Contains(raw, "conditional") {
				t.Fatalf("non-matching conditional check reported: %s", raw)
			}
		})
	}
}

func TestEpicReportValidationHistory(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	report := readEpicReport(t, f, epic, "no-history")
	reportFact(t, report, "VALIDATIONS", "", "No validations recorded")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Original claim", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "add"), "epic.validation.add")
	pendingFirst := readEpicReport(t, f, epic, "first-pending")
	approveTestEpic(t, f, epic)
	shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	firstApproval := shown["epic_approval"].(map[string]any)["decision_id"].(string)
	lifecycleResult(t, f.run("--json", "epic", "validation", "update", epic, "V1", "--claim", "Intermediate claim", "--verifier", "review:code", "--actor", "agent:builder", "--idempotency-key", "update"), "epic.validation.update")
	lifecycleResult(t, f.run("--json", "epic", "validation", "remove", epic, "V1", "--actor", "agent:builder", "--idempotency-key", "remove"), "epic.validation.remove")
	pendingRemoval := readEpicReport(t, f, epic, "removal-pending")
	approveTestEpic(t, f, epic)
	shown, _ = lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	secondApproval := shown["epic_approval"].(map[string]any)["decision_id"].(string)
	report = readEpicReport(t, f, epic, "removal-confirmed")
	reportFact(t, report, "PLAN CHANGES", "", "V1", "revision 3", "removed", "confirmed by approval "+secondApproval, "human:mark")
	reportFact(t, pendingFirst, "PLAN CHANGES", "", "V1", "revision 1", "Original claim", "awaiting first approval")
	reportFact(t, pendingRemoval, "PLAN CHANGES", "", "V1", "revision 3", "removed since approval", "awaiting approval")
	reportFact(t, pendingRemoval, "VALIDATIONS", "", "No active validations", "history recorded")
	reportFact(t, report, "PLAN CHANGES", "", "V1", "revision 1", "Original claim", "confirmed by approval "+firstApproval, "human:mark")
	reportFact(t, report, "PLAN CHANGES", "", "V1", "revision 2", "Intermediate claim", "superseded before approval")
	reportFact(t, report, "VALIDATIONS", "", "No active validations", "history recorded")
	if raw := mustJSON(t, report); strings.Contains(raw, "awaiting approval") || strings.Contains(raw, "No validations recorded") {
		t.Fatalf("reapproved history mislabeled: %s", raw)
	}
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Later claim", "--verifier", "review:code", "--actor", "agent:builder", "--idempotency-key", "later"), "epic.validation.add")
	report = readEpicReport(t, f, epic, "later-addition")
	reportFact(t, report, "PLAN CHANGES", "", "V1", "revision 3", "removed", "confirmed by approval "+secondApproval)
	reportFact(t, report, "PLAN CHANGES", "", "V2", "revision 4", "Later claim", "awaiting approval")
	reportFact(t, report, "VALIDATIONS", "", "V2", "Later claim", "missing")
}
