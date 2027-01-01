//go:build fid_epic_rehearsal

package main

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/mergework"
)

func TestPreApprovalRehearsalUpdateStopsOnRedMain(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"plan", "record"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			m, main := cleanUpdateStopFixture(t)
			key := "actions/runs?head_sha=" + main + "&per_page=100&page=1&branch=trunk&event=push"
			runs := m.remote[key].(map[string]any)["runs"].([]github.WorkflowRun)
			runs[0].Conclusion = "failure"
			run := func() commandExecutionResult {
				if route == "plan" {
					return runEpicLoopCommand(m, newEpicUpdateCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop")
				}
				return recordCleanUpdateStopFixture(t, m)
			}
			if result := run(); result.err == nil || !strings.Contains(result.stderr, "default branch CI is not green") {
				t.Fatalf("red main was not refused: %+v", result)
			}
			assertRunStopped(t, m, main, "fid merge clear")
			m.greenDefault(t, main)
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %+v", rebuilt)
			}
			if result := run(); result.err == nil {
				t.Fatal("green main erased the recorded stop")
			}
			lifecycleResult(t, m.f.run("--json", "merge", "clear", "--actor", "human:mark", "--reason", "CI fixed"), "merge.clear")
			assertRunCurrent(t, m)
			if result := run(); result.err != nil {
				t.Fatalf("cleared update was refused: %+v", result)
			}
		})
	}
}

func TestPreApprovalRehearsalCleanUpdateExactPRStopsRun(t *testing.T) {
	t.Parallel()
	m, _ := cleanUpdateStopFixture(t)
	pr := m.remote["pr"].(map[string]any)
	pr["baseRefName"] = "trunk"
	if result := recordCleanUpdateStopFixture(t, m); result.err == nil || !strings.Contains(result.stderr, "base-branch mismatch") {
		t.Fatalf("retargeted update PR was not refused: %+v", result)
	}
	pr["baseRefName"] = m.request.Target.Branch
	assertRunStopped(t, m, m.request.PR, "got trunk", "withdraw")
	if result := recordCleanUpdateStopFixture(t, m); result.err == nil {
		t.Fatal("repairing the update PR erased the confirmed stop")
	}
}

func TestPreApprovalRehearsalUpdateLateHistoryStopsRun(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"plan", "repair", "record"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			m, main := cleanUpdateStopFixture(t)
			branch := m.request.Target.Branch
			ref := "refs/remotes/origin/" + branch
			endpoint := "git/ref/heads/" + url.PathEscape(branch)
			base, unaccounted := m.request.Base, m.request.Head
			runner := m.runner(t)
			reads := 0
			duringRead := func(ctx context.Context, args, env []string) github.Result {
				response := runner(ctx, args, env)
				exact := len(args) == 7 && args[0] == "pr" && args[1] == "view" && strings.Contains(args[6], "isDraft")
				branchTip := len(args) > 5 && args[5] == "repos/"+practiceRepo+"/"+endpoint
				if route == "record" && exact || route != "record" && branchTip {
					reads++
					if reads == 2 {
						identityGit(t, m.f.workspace, "update-ref", ref, unaccounted)
						m.remote[endpoint] = practiceBranchRef(branch, unaccounted)
					}
				}
				return response
			}
			var err error
			switch route {
			case "plan":
				_, err = mergework.PlanEpicUpdateForWork(t.Context(), m.options, m.epic, m.request.Target.RunID, mergework.UpdateRequest{}, duringRead)
			case "repair":
				request := mergework.UpdateRequest{Repair: true, Early: "Resolve duplicate implementation", Base: base, Main: main}
				_, err = mergework.PlanEpicUpdateForWork(t.Context(), m.options, m.epic, m.request.Target.RunID, request, duringRead)
			case "record":
				_, err = mergework.RecordCleanEpicUpdateForWork(t.Context(), m.options, m.request, "", duringRead)
			}
			if reads < 2 || err == nil || !strings.Contains(err.Error(), "unaccounted commit") {
				t.Fatalf("late history violation was not refused: reads=%d, err=%v", reads, err)
			}
			identityGit(t, m.f.workspace, "update-ref", ref, base)
			m.remote[endpoint] = practiceBranchRef(branch, base)
			assertRunStopped(t, m, unaccounted, "unaccounted commit", "withdraw")
		})
	}
}

func TestPreApprovalRehearsalRepairQuestionStopsRun(t *testing.T) {
	t.Parallel()
	m, main := cleanUpdateStopFixture(t)
	repair := requestCleanUpdateRepair(t, m, m.request.Base, main)
	hold := claimReportTask(t, m.f, m.epic, repair)
	lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-start"), "task.start")
	lifecycleResult(t, m.f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--waiting", "Which conflict resolution is intended?", "--idempotency-key", "repair-question"), "hold.park")
	assertRunStopped(t, m, repair, "Which conflict resolution is intended?", "fid answer")
	lifecycleResult(t, m.f.run("--json", "answer", repair, "Keep the epic behavior", "--actor", "human:mark"), "task.answer")
	assertRunCurrent(t, m)
}

func TestPreApprovalRehearsalUncountedCleanUpdateStopsRun(t *testing.T) {
	t.Parallel()
	m, _ := cleanUpdateStopFixture(t)
	attempt, err := mergework.RecordCleanEpicUpdate(t.Context(), m.options, m.request, "", m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	m.mergedResponse(attempt)
	m.remote["pr"].(map[string]any)["baseRefName"] = "trunk"
	observation, err := mergework.ObserveEpicMerge(t.Context(), m.options, attempt.ID, m.runner(t))
	if err == nil || observation.InEpic || observation.ID == "" {
		t.Fatalf("mismatched clean update counted: %+v, %v", observation, err)
	}
	assertRunStopped(t, m, "unaccounted commit", attempt.ID, observation.Commit.SHA)
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %+v", rebuilt)
	}
	assertRunStopped(t, m, "unaccounted commit", attempt.ID, "withdraw")
}

func TestPreApprovalRehearsalLostUpdateSourceStopsRun(t *testing.T) {
	t.Parallel()
	m, main := cleanUpdateStopFixture(t)
	attempt, err := mergework.RecordCleanEpicUpdate(t.Context(), m.options, m.request, "", m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	merged := practiceHistoryCommit(t, m, m.tree, "Merge update PR", m.request.Base, m.request.Head)
	m.mergedResponse(attempt)
	m.remote["pr"].(map[string]any)["mergeCommit"] = map[string]any{"oid": merged}
	m.remote["git/commits/"+merged] = map[string]any{"sha": merged, "tree": m.tree, "parents": []string{m.request.Base, m.request.Head}}
	m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, merged)
	if observed, err := mergework.ObserveEpicMerge(t.Context(), m.options, attempt.ID, m.runner(t)); err != nil || !observed.InEpic {
		t.Fatalf("accounted update refused: %+v, %v", observed, err)
	}
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/"+m.request.Target.Branch, merged)
	start := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", main+"^"))
	setHistoricalMain(t, m, start)
	verify := func() error {
		return mergework.VerifyEpicRunForWork(t.Context(), m.options, m.epic, m.request.Target.RunID, m.runner(t))
	}
	if err := verify(); err == nil || !strings.Contains(err.Error(), "no longer includes recorded update source") {
		t.Fatalf("rewritten main was not refused: %v", err)
	}
	setHistoricalMain(t, m, main)
	assertRunStopped(t, m, "recorded update source", main, "withdraw")
	if err := verify(); err == nil {
		t.Fatal("restoring the accounted source erased the history violation")
	}
}

func TestPreApprovalRehearsalRepairStopsUseEditedPaths(t *testing.T) {
	t.Parallel()
	for _, edit := range []bool{false, true} {
		t.Run(map[bool]string{false: "inherited", true: "edited"}[edit], func(t *testing.T) {
			t.Parallel()
			m, main := cleanUpdateStopFixtureWithPath(t, "protected/incoming.md")
			base := m.request.Base
			repair := requestCleanUpdateRepair(t, m, base, main)
			hold := claimReportTask(t, m.f, m.epic, repair)
			lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-start"), "task.start")
			identityGit(t, m.f.workspace, "checkout", "--detach", base)
			runGitForTest(t, m.f.workspace, "merge", "--no-ff", "--no-edit", main)
			var head string
			if edit {
				head = reportCommit(t, m.f, "protected/changed.md")
			} else {
				head = strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
			}
			pr := &github.PullRequest{Number: 64, URL: m.request.PR, State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: m.request.Target.Branch}
			lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-check"), "check.execute")
			lifecycleResult(t, runEpicTargetHandoff(t, m.f, doneRunner(t, doneeval.GitHubFacts{PR: pr}, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-handoff", "--pr", pr.URL), "task.handoff")
			if edit {
				assertRunStopped(t, m, "protected/changed.md", "withdraw")
				return
			}
			assertRunCurrent(t, m)
			reviewRoot := gittest.AddWorktree(t, m.f.workspace)
			identityGit(t, reviewRoot, "checkout", "--detach", head)
			review, _ := lifecycleResult(t, executeCommandForTest(reviewRoot, "--json", "next", "--epic", m.epic), "next.get")
			if review["kind"] != "review" || review["task"].(map[string]any)["id"] != repair {
				t.Fatalf("inherited main restriction blocked repair review: %v", review)
			}
		})
	}
}

func cleanUpdateStopFixture(t *testing.T) (*epicPermitFixture, string) {
	t.Helper()
	return cleanUpdateStopFixtureWithPath(t, "independent.md")
}

func cleanUpdateStopFixtureWithPath(t *testing.T, path string) (*epicPermitFixture, string) {
	t.Helper()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	start := m.request.Base
	base := recordEpicHistoryMerge(t, m)
	identityGit(t, m.f.workspace, "checkout", "--detach", start)
	main := reportCommit(t, m.f, path)
	setHistoricalMain(t, m, main)
	plan, err := mergework.PlanEpicUpdate(t.Context(), m.options, m.epic, m.request.Target.RunID, mergework.UpdateRequest{}, m.runner(t))
	if err != nil || plan.State != "clean" {
		t.Fatalf("clean update plan = %+v, %v", plan, err)
	}
	head := practiceHistoryCommit(t, m, plan.Update.Tree, "Bring main in", base, main)
	m.request.Base, m.request.Head, m.request.HandoffID = base, head, ""
	m.request.PR = "https://github.com/example/practice/pull/64"
	m.facts = doneeval.GitHubFacts{PR: &github.PullRequest{Number: 64, URL: m.request.PR, State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: m.request.Target.Branch}}
	m.tree = plan.Update.Tree
	m.remote = m.greenResponses(t)
	m.greenDefault(t, main)
	m.options.TaskID = m.epic
	return m, main
}

func recordCleanUpdateStopFixture(t *testing.T, m *epicPermitFixture) commandExecutionResult {
	t.Helper()
	return runEpicLoopCommand(m, newEpicMergeRecordCommand(m.runner(t)), m.epic, "--actor", "agent:loop",
		"--handoff", "", "--head", m.request.Head, "--base", m.request.Base, "--pr", m.request.PR,
		"--run-id", m.request.Target.RunID, "--branch", m.request.Target.Branch)
}
