//go:build fid_epic_rehearsal

package main

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalJudgeReturnsOnce(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, false)
	input := judgeInput("HOLD")
	delete(input, "lane_raise")
	input["reason"] = "Repair the missing safety check"
	first := recordReviewTask(t, m.f, input, "first-hold", "agent:sol-judge", m.task)
	lifecycleResult(t, first, "review.record")
	assertRunJudgeRework(t, m)
	before := startEventCount(t, m.f.workspace)
	if retry := recordReviewTask(t, m.f, input, "first-hold", "agent:sol-judge", m.task); retry.err != nil || retry.stdout != first.stdout || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("first HOLD retry added a return: %#v", retry)
	}
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	assertRunJudgeRework(t, m)
	claimed, _ := lifecycleResult(t, m.f.run("--json", "next", "--claim", "--epic", m.epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold := claimed["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-start"), "task.start")
	head := reportCommit(t, m.f, "repair.go")
	m.facts.PR.HeadSHA = head
	lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-check"), "check.execute")
	lifecycleResult(t, runEpicTargetHandoff(t, m.f, doneRunner(t, m.facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-handoff", "--pr", m.facts.PR.URL), "task.handoff")
	primary := reviewInput()
	primary["reviewer"].(map[string]any)["session_id"] = "repair-primary"
	lifecycleResult(t, recordReviewTask(t, m.f, primary, "repair-primary", "agent:reviewer", m.task), "review.record")
	separate := reviewInput()
	separate["stream"] = "separate"
	separate["reviewer"].(map[string]any)["session_id"] = "repair-separate"
	lifecycleResult(t, recordReviewTask(t, m.f, separate, "repair-separate", "agent:reviewer", m.task), "review.record")
	input["reason"] = "Safety check is still missing"
	input["reviewer"].(map[string]any)["session_id"] = "judge-second"
	lifecycleResult(t, recordReviewTask(t, m.f, input, "second-hold", "agent:sol-judge", m.task), "review.record")
	assertRunStopped(t, m, "second judge HOLD", "Safety check is still missing")
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	assertRunStopped(t, m, "second judge HOLD", "Safety check is still missing")
	linked := gittest.AddWorktree(t, m.f.workspace)
	next, _ := lifecycleResult(t, executeCommandForTest(linked, "--json", "next", "--epic", m.epic), "next.get")
	if next["kind"] != "none" {
		t.Fatalf("another worktree got stopped work: %v", next)
	}
}

func assertRunJudgeRework(t *testing.T, m *epicPermitFixture) {
	t.Helper()
	next, _ := lifecycleResult(t, m.f.run("--json", "next", "--epic", m.epic), "next.get")
	if next["kind"] != "rework" || next["task"].(map[string]any)["id"] != m.task {
		t.Fatalf("first HOLD did not return work to the builder: %v", next)
	}
	receipt, ok := next["judge_rework"].(map[string]any)
	if !ok || receipt["handoff_id"] != m.request.HandoffID || receipt["reason"] != "Repair the missing safety check" {
		t.Fatalf("missing judge reason in rework selection: %v", next)
	}
	reviews := m.f.run("--json", "review", "list", m.task)
	if reviews.err != nil || !strings.Contains(reviews.stdout, "Repair the missing safety check") {
		t.Fatalf("builder cannot read HOLD reason: %#v", reviews)
	}
}

func assertRunStopped(t *testing.T, m *epicPermitFixture, reasons ...string) {
	t.Helper()
	status, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	run := status["epic_run"].(map[string]any)
	if run["state"] != "paused" {
		t.Fatalf("run is not stopped: %v", run)
	}
	text := m.f.run("status")
	for _, reason := range reasons {
		if text.err != nil || !strings.Contains(strings.Join(strings.Fields(text.stdout), " "), reason) {
			t.Fatalf("status missing %q: %#v", reason, text)
		}
	}
	next, _ := lifecycleResult(t, m.f.run("--json", "next", "--epic", m.epic), "next.get")
	if next["kind"] != "none" {
		t.Fatalf("stopped run offered work: %v", next)
	}
}

func TestPreApprovalRehearsalRunWaitsForAnswer(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	approveWithdrawalTestRun(t, f, epic)
	hold := reportStart(t, f, epic, task)
	lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--waiting", "Which format should the export use?", "--idempotency-key", "question"), "hold.park")
	m := &epicPermitFixture{f: f, epic: epic, task: task}
	assertRunStopped(t, m, "Which format should the export use?", "fid answer")
	lifecycleResult(t, f.run("--json", "answer", task, "Use JSON", "--actor", "human:mark"), "task.answer")
	assertRunCurrent(t, m)
}

func TestPreApprovalRehearsalRunReworkCap(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", false, false, false, func(raw string) string {
		return strings.Replace(raw, "[lanes.assured]", "[lanes.assured]\nrework_cap = 0", 1)
	})
	lifecycleResult(t, recordReviewTask(t, m.f, changesInput("primary"), "changes", "agent:reviewer", m.task), "review.record")
	assertRunStopped(t, m, "rework cap", "fid rework allow")
	lifecycleResult(t, m.f.run("--json", "rework", "allow", m.task, "--rounds", "1", "--actor", "human:mark", "--reason", "One more repair"), "task.rework-allow")
	assertRunCurrent(t, m)
}

func assertRunCurrent(t *testing.T, m *epicPermitFixture) {
	t.Helper()
	status, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	if run := status["epic_run"].(map[string]any); run["state"] != "current" {
		t.Fatalf("run did not resume: %v", run)
	}
}

func TestPreApprovalRehearsalRedMainStopsUntilClear(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"verify", "permit"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			key := "actions/runs?head_sha=" + m.request.Base + "&per_page=100&page=1&branch=trunk&event=push"
			runs := m.remote[key].(map[string]any)["runs"].([]github.WorkflowRun)
			runs[0].Conclusion = "failure"
			var result commandExecutionResult
			if route == "verify" {
				result = runEpicLoopCommand(m, newEpicMergeVerifyCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop")
			} else {
				req := m.request
				result = runEpicLoopCommand(m, newEpicMergeRecordCommand(m.runner(t)), m.task, "--actor", "agent:loop", "--handoff", req.HandoffID, "--head", req.Head, "--base", req.Base, "--pr", req.PR, "--run-id", req.Target.RunID, "--branch", req.Target.Branch)
			}
			if result.err == nil || !strings.Contains(result.stderr, "default branch CI is not green") {
				t.Fatalf("red default CI was not refused: %#v", result)
			}
			assertRunStopped(t, m, "default branch CI", "fid merge clear", m.request.Base)
			if route == "verify" {
				assertStopRecovered(t, m, m.request.Base, "fid merge clear")
			}
			runs[0].Conclusion, runs[0].Attempt = "success", 2
			if route == "permit" {
				newer := practiceHistoryCommit(t, m, m.request.Base+"^{tree}", "Independent default advance", m.request.Base)
				identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", newer)
				m.greenDefault(t, newer)
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			assertRunStopped(t, m, "default branch CI", "fid merge clear")
			if err := mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t)); err == nil {
				t.Fatal("green rerun resumed without a person")
			}
			denied := m.f.run("--json", "merge", "clear", "--actor", "agent:loop", "--reason", "Green rerun")
			if denied.err == nil {
				t.Fatal("agent cleared the stop")
			}
			lifecycleResult(t, m.f.run("--json", "merge", "clear", "--actor", "human:mark", "--reason", "Green rerun"), "merge.clear")
			assertRunCurrent(t, m)
			if err := mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t)); err != nil {
				t.Fatalf("cleared green run: %v", err)
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			assertRunCurrent(t, m)
		})
	}
}

func TestPreApprovalRehearsalHistoryViolationStopsRun(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	m.remote["pr"].(map[string]any)["baseRefName"] = "trunk"
	result := runEpicLoopCommand(m, newEpicMergeVerifyCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop")
	if result.err == nil || !strings.Contains(result.stderr, "base-branch mismatch") {
		t.Fatalf("history violation was not refused: %#v", result)
	}
	assertRunStopped(t, m, "base-branch mismatch", "withdraw")
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	assertRunStopped(t, m, "base-branch mismatch", "withdraw")
}

func TestPreApprovalRehearsalProtectedChangeStopsRun(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "protected/rule.go", false, false, false)
	assertRunStopped(t, m, "protected path", "protected/rule.go", "withdraw")
	m.refuseInitial(t, "protected path")
}

func TestPreApprovalRehearsalCheckDefinitionReturnsOnce(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "Makefile", false, false, false)
	next, _ := lifecycleResult(t, m.f.run("--json", "next", "--claim", "--epic", m.epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if next["kind"] != "rework" || next["task"].(map[string]any)["id"] != m.task || !strings.Contains(next["check_path_rework"].(map[string]any)["reason"].(string), "Makefile") {
		t.Fatalf("check definition did not return to builder: %v", next)
	}
	hold := next["hold"].(map[string]any)["id"].(string)
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	resumed, _ := lifecycleResult(t, m.f.run("--json", "next", "--epic", m.epic), "next.get")
	if resumed["kind"] != "resume" || resumed["check_path_rework"] == nil {
		t.Fatalf("resume lost path return: %v", resumed)
	}
	lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "path-repair-start"), "task.start")
	head := reportCommit(t, m.f, "repair.go") // The check definition remains changed.
	m.facts.PR.HeadSHA = head
	lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "path-repair-check"), "check.execute")
	lifecycleResult(t, runEpicTargetHandoff(t, m.f, doneRunner(t, m.facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "path-repair-handoff", "--pr", m.facts.PR.URL), "task.handoff")
	assertRunStopped(t, m, "check definition", "Makefile", "withdraw")
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, q)
	if _, err := epicrun.ValidateTaskTarget(q, m.task, &m.request.Target); err == nil || !strings.Contains(err.Error(), "check definition") {
		t.Fatalf("recorded admission allowed a second restricted hand-off: %v", err)
	}
}

func assertStopRecovered(t *testing.T, m *epicPermitFixture, reason, action string) {
	t.Helper()
	archive := filepath.Join(t.TempDir(), "stop.zip")
	lifecycleResult(t, m.f.run("--json", "export", "create", archive), "export.create")
	imported := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported, "--json", "export", "import", archive, "--repository", imported, "--idempotency-key", "import-stop"), "export.import")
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
		status, _ := lifecycleResult(t, executeCommandForTest(root, "--json", "status"), "project.status")
		run := status["epic_run"].(map[string]any)
		stop, ok := run["stop"].(map[string]any)
		if run["state"] != "paused" || !ok || !strings.Contains(stop["summary"].(string), reason) || !strings.Contains(stop["next_action"].(string), action) {
			t.Fatalf("recovery lost the observed stop: %v", run)
		}
	}
}

func TestPreApprovalRehearsalWaitingMainDoesNotLatchStop(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	key := "actions/runs?head_sha=" + m.request.Base + "&per_page=100&page=1&branch=trunk&event=push"
	runs := m.remote[key].(map[string]any)["runs"].([]github.WorkflowRun)
	runs[0].Status, runs[0].Conclusion = "in_progress", ""
	before := startEventCount(t, m.f.workspace)
	result := runEpicLoopCommand(m, newEpicMergeVerifyCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop")
	if result.err == nil || !strings.Contains(result.stderr, `"code":"done-ci-waiting"`) || !strings.Contains(result.stderr, `"retryable":true`) || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("pending CI should be retryable without a stop receipt: %#v", result)
	}
	assertRunCurrent(t, m)
	runs[0].Status, runs[0].Conclusion = "completed", "success"
	lifecycleResult(t, runEpicLoopCommand(m, newEpicMergeVerifyCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop"), "merge.epic-verify")
}

func TestPreApprovalRehearsalUnaccountedCommitStopsRun(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/"+m.request.Target.Branch, m.request.Head)
	// A stale local ref alone cannot permanently stop the run.
	before := startEventCount(t, m.f.workspace)
	stale := runEpicLoopCommand(m, newEpicMergeVerifyCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop")
	if stale.err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("stale tracking ref was latched as unaccounted history: %#v", stale)
	}
	assertRunCurrent(t, m)
	m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, m.request.Head)
	result := runEpicLoopCommand(m, newEpicMergeVerifyCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop")
	if result.err == nil || !strings.Contains(result.stderr, m.request.Head) {
		t.Fatalf("unaccounted commit escaped verification: %#v", result)
	}
	assertRunStopped(t, m, "unaccounted commit", m.request.Head, "withdraw")
}

func TestPreApprovalRehearsalWithdrawalStatusNamesDecision(t *testing.T) {
	t.Parallel()
	f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	approveWithdrawalTestRun(t, f, epic)
	lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Requirements are wrong"), "epic.withdraw")
	status := f.run("status")
	if status.err != nil || !strings.Contains(strings.Join(strings.Fields(status.stdout), " "), "Requirements are wrong") || !strings.Contains(status.stdout, "withdrawn") {
		t.Fatalf("withdrawal status missing: %#v", status)
	}
}

func TestPreApprovalRehearsalExistingProjectStopPausesRun(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	m.stopAutomaticMerges(t)
	assertRunStopped(t, m, "automatic merges stopped", "fid merge clear")
	lifecycleResult(t, m.f.run("--json", "merge", "clear", "--actor", "human:mark", "--reason", "Investigated red CI"), "merge.clear")
	assertRunCurrent(t, m)
}

func TestPreApprovalRehearsalPersonHoldStopsRun(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, false)
	lifecycleResult(t, m.f.run("--json", "hold", m.task, "--actor", "human:mark", "--reason", "Wait for decision"), "task.hold")
	assertRunStopped(t, m, "held by human:mark", "Wait for decision", "withdraw")
}

func TestPreApprovalRehearsalUncountedMergeStopsRun(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	attempt, err := mergework.RecordEpicMergeAttempt(context.Background(), m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	m.mergedResponse(attempt)
	m.remote["pr"].(map[string]any)["baseRefName"] = "trunk"
	observation, err := mergework.ObserveEpicMerge(context.Background(), m.options, attempt.ID, m.runner(t))
	if err == nil || observation.InEpic {
		t.Fatalf("mismatch counted: %+v, %v", observation, err)
	}
	assertRunStopped(t, m, "unaccounted commit", attempt.ID, observation.Commit.SHA)
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	assertRunStopped(t, m, "unaccounted commit", attempt.ID)
}

func TestPreApprovalRehearsalCheckDefinitionRepairResumesRun(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "Makefile", false, false, false)
	next, _ := lifecycleResult(t, m.f.run("--json", "next", "--claim", "--epic", m.epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if next["kind"] != "rework" {
		t.Fatalf("check change not returned: %v", next)
	}
	hold := next["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "restore-start"), "task.start")
	identityGit(t, m.f.workspace, "rm", "Makefile")
	head := reportCommit(t, m.f, "work.go")
	m.facts.PR.HeadSHA = head
	lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "restore-check"), "check.execute")
	h, _ := lifecycleResult(t, runEpicTargetHandoff(t, m.f, doneRunner(t, m.facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "restore-handoff", "--pr", m.facts.PR.URL), "task.handoff")
	assertRunCurrent(t, m)
	m.request.Head, m.request.HandoffID = head, h["handoff_id"].(string)
	m.tree = strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", head+"^{tree}"))
	m.remote = m.greenResponses(t)
	lifecycleResult(t, recordReviewTask(t, m.f, reviewInput(), "restore-primary", "agent:reviewer", m.task), "review.record")
	separate := reviewInput()
	separate["stream"] = "separate"
	separate["reviewer"].(map[string]any)["session_id"] = "restore-separate"
	lifecycleResult(t, recordReviewTask(t, m.f, separate, "restore-separate", "agent:reviewer", m.task), "review.record")
	m.recordJudge(t, "MERGE")
	if _, err := mergework.PrepareEpicMerge(context.Background(), m.options, m.request, m.runner(t)); err != nil {
		t.Fatalf("restored check definition still blocked permission: %v", err)
	}
	// A new definition on main can make the second hand-off restricted
	// even though its own recorded policy allowed it.
	m.changeDefaultPolicy(t, func(raw string) string {
		return strings.Replace(raw, "defined_by = ['Makefile']", "defined_by = ['Makefile', 'work.go']", 1)
	})
	assertRunStopped(t, m, "check definition", "work.go", "withdraw")
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	assertRunStopped(t, m, "check definition", "work.go", "withdraw")
}
