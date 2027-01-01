//go:build fid_epic_rehearsal

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergework"
)

func TestPreApprovalRehearsalRedMainDuringFetchStopsRun(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"verify", "record"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			base := m.request.Base
			key := "actions/runs?head_sha=" + base + "&per_page=100&page=1&branch=trunk&event=push"
			runs := m.remote[key].(map[string]any)["runs"].([]github.WorkflowRun)
			runs[0].Conclusion = "failure"
			newer := practiceHistoryCommit(t, m, base+"^{tree}", "Independent green default advance", base)
			runner := m.runner(t)
			fetched := false
			duringFetch := func(ctx context.Context, args, env []string) github.Result {
				response := runner(ctx, args, env)
				if len(args) > 5 && args[5] == "repos/"+practiceRepo+"/"+key {
					// Another worktree fetches after the red result was read.
					identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", newer)
					m.greenDefault(t, newer)
					fetched = true
				}
				return response
			}
			var result commandExecutionResult
			if route == "verify" {
				result = runEpicLoopCommand(m, newEpicMergeVerifyCommand(duringFetch), m.epic, m.request.Target.RunID, "--actor", "agent:loop")
			} else {
				req := m.request
				result = runEpicLoopCommand(m, newEpicMergeRecordCommand(duringFetch), m.task, "--actor", "agent:loop", "--handoff", req.HandoffID, "--head", req.Head, "--base", req.Base, "--pr", req.PR, "--run-id", req.Target.RunID, "--branch", req.Target.Branch)
			}
			if !fetched || result.err == nil || !strings.Contains(result.stderr, "default branch CI is not green") {
				t.Fatalf("concurrent fetch did not encounter red CI: %#v", result)
			}
			assertRunStopped(t, m, "default branch CI", base, "ci run 1 attempt 1: failure", "fid merge clear")
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			assertRunStopped(t, m, base, "fid merge clear")
			verify := func() error {
				return mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t))
			}
			if err := verify(); err == nil || !strings.Contains(err.Error(), base) {
				t.Fatalf("green advancement escaped the recorded stop: %v", err)
			}
			lifecycleResult(t, m.f.run("--json", "merge", "clear", "--actor", "human:mark", "--reason", "Investigated the failed CI"), "merge.clear")
			if err := verify(); err != nil {
				t.Fatalf("green advancement refused after person cleared the stop: %v", err)
			}
			assertRunCurrent(t, m)
		})
	}
}

func TestPreApprovalRehearsalUnrelatedDefaultHistoryStopsRun(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	base := m.request.Base
	unrelated := practiceHistoryCommit(t, m, base+"^{tree}", "Replacement default history")
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", unrelated)
	verify := func() commandExecutionResult {
		return runEpicLoopCommand(m, newEpicMergeVerifyCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop")
	}
	before := startEventCount(t, m.f.workspace)
	if stale := verify(); stale.err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("unconfirmed replacement was accepted or stopped the run: %#v", stale)
	}
	assertRunCurrent(t, m)
	m.greenDefault(t, unrelated)
	if result := verify(); result.err == nil || !strings.Contains(result.stderr, unrelated) {
		t.Fatalf("unrelated default history was not refused: %#v", result)
	}
	assertRunStopped(t, m, "no longer descends from run base", unrelated, base, "withdraw")
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	assertRunStopped(t, m, unrelated, "withdraw")

	// Even restoring the original branch cannot erase the observed violation.
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
	m.greenDefault(t, base)
	if result := verify(); result.err == nil || !strings.Contains(result.stderr, unrelated) {
		t.Fatalf("restoring the default branch resumed the stopped run: %#v", result)
	}
	assertRunStopped(t, m, unrelated, "withdraw")
}

func TestPreApprovalRehearsalUnavailableDefaultHistoryDoesNotStopRun(t *testing.T) {
	t.Parallel()
	for _, problem := range []string{"shallow", "missing parent"} {
		t.Run(problem, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			base := m.request.Base
			root := m.f.workspace
			var tip string
			if problem == "shallow" {
				tip = practiceHistoryCommit(t, m, base+"^{tree}", "Default advance", base)
				writeBackupTestFile(t, filepath.Join(root, ".git", "shallow"), tip+"\n")
			} else {
				parent := practiceHistoryCommit(t, m, base+"^{tree}", "Missing parent", base)
				tip = practiceHistoryCommit(t, m, base+"^{tree}", "Default advance", parent)
				if err := os.Remove(filepath.Join(root, ".git", "objects", parent[:2], parent[2:])); err != nil {
					t.Fatal(err)
				}
			}
			identityGit(t, root, "update-ref", "refs/remotes/origin/trunk", tip)
			m.greenDefault(t, tip)
			before := startEventCount(t, root)
			verify := func() error {
				return mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t))
			}
			if err := verify(); err == nil || startEventCount(t, root) != before {
				t.Fatalf("unavailable history was accepted or latched as a stop: %v", err)
			}
			assertRunCurrent(t, m)
			if problem == "shallow" {
				if err := os.Remove(filepath.Join(root, ".git", "shallow")); err != nil {
					t.Fatal(err)
				}
			}
			identityGit(t, root, "update-ref", "refs/remotes/origin/trunk", base)
			m.greenDefault(t, base)
			if err := verify(); err != nil {
				t.Fatalf("available history refused after recovery: %v", err)
			}
			assertRunCurrent(t, m)
		})
	}
}
