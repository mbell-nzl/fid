//go:build fid_epic_rehearsal

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalTaskTarget(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixtureWithTask(t, "sequential", `[".fid.toml"]`, "", "agent:planner", "routine")
	configureEpicTargetMerge(t, f)
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "Agent-filed work", "--lane", "routine", "--actor", "agent:planner", "--idempotency-key", "agent-task"), "issue.create")
	agentTask := created["issue"].(map[string]any)["id"].(string)
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approval: %#v", approved)
	}
	approval := decodeCanonicalResult(t, approved.stdout)
	run := approval["run"].(map[string]any)
	assertTarget := func(fields map[string]any) {
		t.Helper()
		target, ok := fields["target"].(map[string]any)
		if !ok || target["run_id"] != run["id"] || target["branch"] != "epic/"+epic {
			t.Fatalf("target = %v, want run %s and epic/%s", fields["target"], run["id"], epic)
		}
	}
	status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
	for _, item := range status["needs_you"].([]any) {
		need := item.(map[string]any)
		if need["kind"] == "accept" && (need["subject"].(map[string]any)["id"] == agentTask || need["subject"].(map[string]any)["id"] == task) {
			t.Fatalf("status requests individual acceptance for a signed task: %v", need)
		}
		if need["kind"] == "epic-approval" && need["subject"].(map[string]any)["id"] == epic {
			t.Fatalf("status requests a second approval for the run: %v", need)
		}
	}
	linked := *f
	linked.workspace = gittest.AddWorktree(t, f.workspace)
	for _, worktree := range []*statusFixture{f, &linked} {
		next, _ := lifecycleResult(t, worktree.run("--json", "next", "--epic", epic), "next.get")
		if next["task"] == nil || next["task"].(map[string]any)["id"] != task {
			t.Fatalf("next = %v, want the pre-approved task %s", next, task)
		}
		assertTarget(next)
	}
	claimed, _ := lifecycleResult(t, linked.run("--json", "next", "--claim", "--epic", epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if claimed["kind"] != "new" || claimed["task"] == nil || claimed["task"].(map[string]any)["id"] != task {
		t.Fatalf("claim = %v, want the agent-filed task %s covered by pre-approval", claimed, task)
	}
	assertTarget(claimed)
	hold := claimed["hold"].(map[string]any)["id"].(string)
	started, _ := lifecycleResult(t, linked.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	assertTarget(started)
	if started["task_id"] != task || started["approved_brief"].(map[string]any)["approval_id"] != run["id"] {
		t.Fatalf("start did not bind the pre-approved plan: %v", started)
	}
	checked, _ := lifecycleResult(t, linked.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	assertTarget(checked)
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	resumed, _ := lifecycleResult(t, linked.run("--json", "next", "--epic", epic), "next.get")
	assertTarget(resumed)

	head := reportCommit(t, &linked, "notes.md")
	branch := "epic/" + epic
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: run["base"].(map[string]any)["commit"].(string), BaseRef: branch}}
	args := []string{"--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", facts.PR.URL}
	assertExpiredRunHandoffRefused(t, &linked, args)
	before := startEventCount(t, f.workspace)
	for _, wrong := range []string{"trunk", "main", "epic/other", strings.ToLower(branch)} {
		facts.PR.BaseRef = wrong
		refused := runEpicTargetHandoff(t, &linked, doneRunner(t, facts, nil), args...)
		if refused.err == nil || !strings.Contains(refused.stderr, branch) || startEventCount(t, f.workspace) != before {
			t.Fatalf("handoff aimed at %s = %#v, want refusal naming %s and no event", wrong, refused, branch)
		}
	}
	facts.PR.BaseRef = branch
	facts.PR.HeadSHA = facts.PR.BaseSHA
	refused := runEpicTargetHandoff(t, &linked, doneRunner(t, facts, nil), args...)
	if refused.err == nil || !strings.Contains(refused.stderr, branch) || !strings.Contains(refused.stderr, "PR head differs") || startEventCount(t, f.workspace) != before {
		t.Fatalf("handoff with a different PR head = %#v, want refusal naming %s and no event", refused, branch)
	}
	facts.PR.HeadSHA = head
	// The canonical response must confirm the repository named in the run.
	url := facts.PR.URL
	facts.PR.URL = "https://github.com/example/other/pull/63"
	refused = runEpicTargetHandoff(t, &linked, doneRunner(t, facts, nil), args...)
	if refused.err == nil || !strings.Contains(refused.stderr, branch) || !strings.Contains(refused.stderr, "repository mismatch") || startEventCount(t, f.workspace) != before {
		t.Fatalf("handoff with another base repository = %#v", refused)
	}
	facts.PR.URL = url
	// A GitHub default branch change might be invisible to local Git. Even
	// a PR with the exact expected base and head cannot be handed off then.
	greenPR := doneRunner(t, facts, nil)
	refused = runEpicTargetHandoff(t, &linked, func(ctx context.Context, args, env []string) github.Result {
		if len(args) > 5 && args[0] == "api" && args[5] == "repos/example/practice" {
			return practiceDefaultBranch(branch)
		}
		return greenPR(ctx, args, env)
	}, args...)
	if refused.err == nil || !strings.Contains(refused.stderr, branch) || !strings.Contains(refused.stderr, "default branch") || startEventCount(t, f.workspace) != before {
		t.Fatalf("handoff to newly designated default branch = %#v", refused)
	}
	first := runEpicTargetHandoff(t, &linked, doneRunner(t, facts, nil), args...)
	handoff, _ := lifecycleResult(t, first, "task.handoff")
	assertTarget(handoff)
	retry := runEpicTargetHandoff(t, &linked, func(context.Context, []string, []string) github.Result {
		t.Fatal("handoff retry contacted GitHub")
		return github.Result{}
	}, args...)
	if retry.err != nil || retry.stdout != first.stdout {
		t.Fatalf("handoff retry = %#v", retry)
	}
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild after handoff: %#v", rebuilt)
	}
	archive := filepath.Join(t.TempDir(), "run-target.zip")
	lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
	imported := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported, "--json", "export", "import", archive, "--repository", imported, "--idempotency-key", "import-target"), "export.import")
	backup := newBackupFixture(t)
	backup.setTarget(backup.target)
	decodeBackupSuccess(t, backup.backup(f.workspace, "--json"))
	project, err := config.ReadProjectIdentity(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	restored := backup.restoreWorkspace(project)
	decodeRestoreSuccess(t, backup.restore(restored, "--json"))
	for _, root := range []string{imported, restored} {
		shown, _ := lifecycleResult(t, executeCommandForTest(root, "--json", "show", task), "issue.show")
		assertTarget(shown)
		assertTarget(shown["handoff"].(map[string]any))
	}
	assertRunTargetReplayRefusesOrdinaryHandoff(t, imported, branch)
	judge := judgeInput("MERGE")
	delete(judge, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, f, judge, "run-judge", "agent:sol-judge", task), "review.record")
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	assertTarget(shown)
	ready := shown["merge_readiness"].(map[string]any)
	assertTarget(ready)
	if ready["ready"] != false {
		t.Fatalf("run task offered for ordinary merge: %v", ready)
	}
	status, _ = lifecycleResult(t, f.run("--json", "status"), "project.status")
	for _, item := range status["needs_you"].([]any) {
		need := item.(map[string]any)
		if (need["kind"] == "merge" || need["kind"] == "approval") && need["subject"].(map[string]any)["id"] == task {
			t.Fatalf("status offers an ordinary merge for the run: %v", need)
		}
	}
	markTargetMerged(t, &linked, &facts, head)
	assertRunTargetRefusesMergeObservation(t, f, task, handoff["handoff_id"].(string), branch, facts)
	before = startEventCount(t, f.workspace)
	for _, worktree := range []*statusFixture{f, &linked} {
		merge := worktree.run("--json", "merge", "record", task, "--handoff", handoff["handoff_id"].(string), "--head", head, "--attempt", "run-attempt", "--actor", "agent:merger")
		if merge.err == nil || !strings.Contains(merge.stderr, branch) {
			t.Fatalf("ordinary merge of run work = %#v, want refusal naming %s", merge, branch)
		}
		for _, base := range []string{"trunk", "main", "epic/other", branch} {
			facts.PR.BaseRef = base
			finished := runDone(t, worktree, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher")
			if finished.err == nil || !strings.Contains(finished.stderr, branch) {
				t.Fatalf("ordinary completion of run work aimed at %s = %#v", base, finished)
			}
		}
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("ordinary merge or completion recorded an event for the run task")
	}
	lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop run"), "epic.withdraw")
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild after withdrawal: %#v", rebuilt)
	}
	before = startEventCount(t, f.workspace)
	facts.PR.BaseRef = "trunk"
	finished := runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher")
	if finished.err == nil || !strings.Contains(finished.stderr, branch) || startEventCount(t, f.workspace) != before {
		t.Fatalf("withdrawn run handoff escaped to default: %#v", finished)
	}
}

func runEpicTargetHandoff(t *testing.T, f *statusFixture, runner github.Runner, args ...string) commandExecutionResult {
	t.Helper()
	root := newRootCommandAt(f.workspace)
	old, _, err := root.Find([]string{"handoff"})
	if err != nil {
		t.Fatal(err)
	}
	root.RemoveCommand(old)
	root.AddCommand(newHandoffCommand(runner))
	root.SetContext(context.WithValue(root.Context(), displayEnvironmentKey{}, f.commandEnvironment()))
	out, errout := &bytes.Buffer{}, &bytes.Buffer{}
	root.SetOut(out)
	root.SetErr(errout)
	root.SetArgs(args)
	err = root.Execute()
	return commandExecutionResult{stdout: out.String(), stderr: errout.String(), err: err}
}

func TestPreApprovalRehearsalTaskTargetChecks(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	path := filepath.Join(f.workspace, ".fid.toml")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeBackupTestFile(t, path, strings.ReplaceAll(string(original), "checks = []", "checks = ['probe']")+"\n[checks.probe]\nrun = ['true']\ntimeout = '1m'\n")
	base := policyCommit(t, f.workspace)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "notes.md")
	checkArgs := []string{"--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key"}
	ordinary, _ := lifecycleResult(t, f.run(append(slices.Clone(checkArgs), "ordinary-check")...), "check.execute")
	if ordinary["target"] != nil || len(ordinary["checks"].([]any)) != 1 {
		t.Fatalf("ordinary check receipt: %v", ordinary)
	}
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approval: %#v", approved)
	}
	branch := "epic/" + epic
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: branch}}
	args := []string{"--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", facts.PR.URL}
	refused := runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), args...)
	if refused.err == nil || !strings.Contains(refused.stderr, "checks-unsatisfied") {
		t.Fatalf("ordinary check counted for run: %#v", refused)
	}
	checked, _ := lifecycleResult(t, f.run(append(slices.Clone(checkArgs), "run-check")...), "check.execute")
	firstRun := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)["id"]
	if target := checked["target"].(map[string]any); target["branch"] != branch || target["run_id"] != firstRun {
		t.Fatalf("run check: %v", checked)
	}
	lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Start a new run"), "epic.withdraw")
	approved = runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("second pre-approval: %#v", approved)
	}
	secondRun := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)["id"]
	if secondRun == firstRun {
		t.Fatal("second run reused the first run's identity")
	}
	before := startEventCount(t, f.workspace)
	refused = runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), args...)
	if refused.err == nil || !strings.Contains(refused.stderr, "checks-unsatisfied") || startEventCount(t, f.workspace) != before {
		t.Fatalf("prior run check counted for new run on the same branch: %#v", refused)
	}
	newCheck, _ := lifecycleResult(t, f.run(append(slices.Clone(checkArgs), "second-run-check")...), "check.execute")
	if target := newCheck["target"].(map[string]any); target["branch"] != branch || target["run_id"] != secondRun {
		t.Fatalf("second run check: %v", newCheck)
	}
	handoff, _ := lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), args...), "task.handoff")
	if handoff["target"].(map[string]any)["run_id"] != secondRun || handoff["result_ids"].([]any)[0] != newCheck["checks"].([]any)[0].(map[string]any)["id"] {
		t.Fatalf("handoff did not use the run's check: %v", handoff)
	}
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
}

func configureEpicTargetMerge(t *testing.T, f *statusFixture) {
	t.Helper()
	path := filepath.Join(f.workspace, ".fid.toml")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(original), "[lanes.routine]", "[lanes.routine]\nauto_merge = true\npaths = ['**/*.md']", 1)
	writeBackupTestFile(t, path, text+"\n[merge]\nrequired_github_checks = ['quality']\n")
	base := policyCommit(t, f.workspace)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
}

func markTargetMerged(t *testing.T, f *statusFixture, facts *doneeval.GitHubFacts, head string) {
	t.Helper()
	now := f.clock().UTC()
	facts.PR.State, facts.PR.Merged, facts.PR.MergedAt = "MERGED", true, &now
	facts.PR.MergeCommit = strings.Repeat("a", 40)
	facts.PR.BaseRepository = github.Repository{Owner: "example", Name: "practice"}
	facts.HeadTree = strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", head+"^{tree}"))
	ci := completedCI(*facts.PR)
	ci.Runs[0].Conclusion, ci.Runs[0].HeadBranch, ci.Runs[0].URL = "success", "trunk", "https://github.com/example/practice/actions/runs/101"
	facts.CI = &ci
}

func TestPreApprovalRehearsalOtherEpicDefaultRoute(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"current", "paused", "withdrawn"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			assertOtherEpicDefaultRoute(t, state)
		})
	}
}

func assertOtherEpicDefaultRoute(t *testing.T, state string) {
	t.Helper()
	f, epic, runTask := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	configureEpicTargetMerge(t, f)
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approval: %#v", approved)
	}
	other, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Ordinary epic", "--scheduling", "prioritised", "--actor", "human:mark", "--idempotency-key", "ordinary-epic"), "issue.create")
	otherID := other["issue"].(map[string]any)["id"].(string)
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", otherID, "--title", "Ordinary work", "--lane", "routine", "--actor", "human:mark", "--idempotency-key", "ordinary-task"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	approveTestEpic(t, f, otherID)
	if state == "paused" {
		assertPausedRunHoldExpires(t, f, epic, runTask, otherID, task)
	} else if state == "withdrawn" {
		reportStart(t, f, epic, runTask)
		lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop while building"), "epic.withdraw")
		if rebuilt := f.run("rebuild"); rebuilt.err != nil {
			t.Fatalf("rebuild: %#v", rebuilt)
		}
		assertStoppedRunOccupiesWorktree(t, f, epic, runTask, task, state)
		// Started work keeps its original worktree. The other epic can
		// still proceed from a different one.
		linked := *f
		linked.workspace = gittest.AddWorktree(t, f.workspace)
		f = &linked
	}
	claimed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--epic", otherID, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if claimed["target"] != nil || claimed["task"].(map[string]any)["id"] != task {
		t.Fatalf("ordinary claim: %v", claimed)
	}
	hold := claimed["hold"].(map[string]any)["id"].(string)
	started, _ := lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "ordinary-start"), "task.start")
	head := reportCommit(t, f, "ordinary.md")
	checked, _ := lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	pr := "https://github.com/example/practice/pull/63"
	handoff, _ := lifecycleResult(t, runEpicTargetHandoff(t, f, func(context.Context, []string, []string) github.Result {
		t.Fatal("ordinary hand-off contacted GitHub")
		return github.Result{}
	}, "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", pr), "task.handoff")
	for _, fields := range []map[string]any{started, checked, handoff} {
		if fields["target"] != nil {
			t.Fatalf("ordinary receipt acquired an epic target: %v", fields)
		}
	}
	judge := judgeInput("MERGE")
	delete(judge, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, f, judge, "ordinary-judge", "agent:sol-judge", task), "review.record")
	intent, _ := lifecycleResult(t, f.run("--json", "merge", "record", task, "--handoff", handoff["handoff_id"].(string), "--head", head, "--attempt", "ordinary-attempt", "--actor", "agent:merger"), "merge.record")
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: pr, HeadSHA: head, BaseSHA: handoff["base"].(string), BaseRef: "trunk"}}
	markTargetMerged(t, f, &facts, head)
	lifecycleResult(t, f.run("--json", "merge", "finish", intent["id"].(string), "--actor", "agent:merger", "--outcome", "merged", "--merge-commit", facts.PR.MergeCommit), "merge.finish")
	finished, _ := lifecycleResult(t, runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher"), "task.done")
	if finished["status"] != "done" {
		t.Fatalf("ordinary completion: %v", finished)
	}
}

// A live paused-run hold occupies the worktree until expiry. A lapsed
// unstarted task stays paused, but the worktree is available for other work.
func assertPausedRunHoldExpires(t *testing.T, f *statusFixture, epic, runTask, otherID, task string) {
	t.Helper()
	hold := claimReportTask(t, f, epic, runTask)
	addPlanCriterion(t, f, runTask, "Pause while held before start", 1)
	for _, lapsed := range []bool{false, true} {
		if lapsed {
			later := f.clock().Add(2 * time.Hour)
			f.clock = func() time.Time { return later }
		}
		preview, _ := lifecycleResult(t, f.run("--json", "next", "--epic", otherID), "next.get")
		found := false
		for _, raw := range preview["queue"].([]any) {
			entry := raw.(map[string]any)
			if entry["id"] == runTask {
				found = true
				working := entry["working"].(map[string]any)
				if working["hold_id"] != hold || working["lapsed"] != lapsed || entry["status"] != "todo" || entry["run_state"] != "paused" {
					t.Fatalf("paused run hold: %v", entry)
				}
			}
		}
		if !found {
			t.Fatalf("paused run task missing from queue: %v", preview)
		}
		if lapsed {
			if preview["kind"] != "new" || preview["task"].(map[string]any)["id"] != task {
				t.Fatalf("expired, unstarted paused-run hold blocked ordinary work: %v", preview)
			}
			return
		}
		claimed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--epic", otherID, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
		if preview["kind"] != "none" || claimed["kind"] != "none" || claimed["hold"] != nil {
			t.Fatalf("live paused-run hold did not occupy the worktree: %v, %v", preview, claimed)
		}
		assertStoppedRunOccupiesWorktree(t, f, epic, runTask, task, "paused")
	}
}

// An occupied worktree has no selected task even though some queue entries
// are ready. Text must tell the builder what holds this worktree up.
func assertStoppedRunOccupiesWorktree(t *testing.T, f *statusFixture, epic, runTask, otherTask, state string) {
	t.Helper()
	before := startEventCount(t, f.workspace)
	preview, _ := lifecycleResult(t, f.run("--json", "next"), "next.get")
	if preview["kind"] != "none" || preview["task"] != nil || preview["hold"] != nil {
		t.Fatalf("stopped run allowed another task here: %v", preview)
	}
	foundReady := false
	for _, raw := range preview["queue"].([]any) {
		entry := raw.(map[string]any)
		if entry["id"] == otherTask && entry["reason"] == nil {
			foundReady = true
		}
	}
	if !foundReady {
		t.Fatalf("unrelated task no longer ready: %v", preview)
	}
	for _, args := range [][]string{
		{"next"},
		{"next", "--explain"},
		{"next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"},
	} {
		result := f.run(args...)
		if result.err != nil || !strings.Contains(result.stdout, "Worktree occupied by "+runTask) ||
			!strings.Contains(result.stdout, "epic run "+state) || !strings.Contains(result.stdout, "epic/"+epic) {
			t.Fatalf("%v must explain stopped run occupying the worktree: %#v", args, result)
		}
		if slices.Contains(args, "--explain") && (!strings.Contains(result.stdout, otherTask) || !strings.Contains(result.stdout, "ready")) {
			t.Fatalf("explanation lost ready task: %s", result.stdout)
		}
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("stopped run claim wrote new work")
	}
}

// Remove the target from both pieces of the imported hand-off receipt. The
// journal must not accept it as an ordinary hand-off for the signed task.
func assertRunTargetReplayRefusesOrdinaryHandoff(t *testing.T, root, branch string) {
	t.Helper()
	for _, path := range mustJournalPaths(t, root) {
		lines := splitJournalLines(mustReadCommandFile(t, path))
		for i, line := range lines {
			var event journal.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			if event.EventType != "task.handed-off" {
				continue
			}
			for _, effect := range event.Effects {
				switch effect.Table {
				case "handoffs":
					var receipt map[string]any
					if err := json.Unmarshal([]byte(effect.Values["record_json"].(string)), &receipt); err != nil {
						t.Fatal(err)
					}
					delete(receipt, "target")
					effect.Values["record_json"] = mergeAdmissionJSON(t, receipt)
				case "idempotency_results":
					var receipt map[string]any
					if err := json.Unmarshal([]byte(effect.Values["result_json"].(string)), &receipt); err != nil {
						t.Fatal(err)
					}
					delete(receipt["fields"].(map[string]any), "target")
					effect.Values["result_json"] = mergeAdmissionJSON(t, receipt)
				}
			}
			lines[i] = mergeAdmissionJSON(t, event)
			writeBackupTestFile(t, path, strings.Join(lines, "\n")+"\n")
			_, err := journal.RebuildWorkspace(root, fidmigrations.FS)
			if err == nil || !strings.Contains(err.Error(), branch) {
				t.Fatalf("replay accepted hand-off without its run target: %v", err)
			}
			return
		}
	}
	t.Fatal("imported hand-off event was missing")
}

func assertRunTargetRefusesMergeObservation(t *testing.T, f *statusFixture, task, handoff, branch string, facts doneeval.GitHubFacts) {
	t.Helper()
	pr := *facts.PR
	pr.BaseRef = "trunk"
	before := startEventCount(t, f.workspace)
	options := mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, TaskID: task, Actor: "agent:observer", Clock: f.clock}
	if _, err := mergework.RecordMerge(options, handoff, pr, facts.HeadTree); err == nil || !strings.Contains(err.Error(), branch) {
		t.Fatalf("ordinary merge observation: %v", err)
	}
	at := f.clock().UTC().Truncate(time.Second)
	merge := mergerecord.Merge{ID: "MRG-abc123", Attribution: mergerecord.Manual, TaskID: task, HandoffID: handoff, PR: pr.URL, Number: pr.Number, Repository: pr.BaseRepository.String(), BaseBranch: pr.BaseRef, MergeCommit: pr.MergeCommit, HeadSHA: pr.HeadSHA, HeadTree: facts.HeadTree, MergedAt: pr.MergedAt.UTC().Format(time.RFC3339), ObservedAt: at.Format(time.RFC3339)}
	event := mergeAdmissionEvent(at, "merge.observed", "merge.observe", "merge", merge.ID, "merge_observations", map[string]any{"task_id": task, "handoff_id": handoff, "merge_commit": pr.MergeCommit, "record_json": mergeAdmissionJSON(t, merge)})
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	if err := journal.DryRunProjectEvent(q, event); err == nil || !strings.Contains(err.Error(), branch) {
		t.Fatalf("ordinary merge event was admitted: %v", err)
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("refused merge observation wrote an event")
	}
}
