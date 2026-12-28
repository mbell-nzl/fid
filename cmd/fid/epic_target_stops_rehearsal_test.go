//go:build fid_epic_rehearsal

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestPreApprovalRehearsalTaskTargetPausedAndWithdrawn(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"paused", "withdrawn"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			approveTestEpic(t, f, epic) // The ordinary approval must never bypass the run's stop.
			approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if approved.err != nil {
				t.Fatalf("pre-approval: %#v", approved)
			}
			run := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)
			hold := reportStart(t, f, epic, task)
			head := reportCommit(t, f, "notes.md")
			branch := "epic/" + epic
			pr := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: run["base"].(map[string]any)["commit"].(string), BaseRef: branch}}
			handoff := []string{"--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", pr.PR.URL}
			if state == "paused" {
				addPlanCriterion(t, f, task, "Changed requirements", 1)
			} else {
				// Withdraw while the PR observation is in flight. The writer
				// must read the ledger again before committing the hand-off.
				before := startEventCount(t, f.workspace)
				refused := runEpicTargetHandoff(t, f, doneRunner(t, pr, func() {
					lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop before hand-off"), "epic.withdraw")
				}), handoff...)
				if refused.err == nil || !strings.Contains(refused.stderr, "withdrawn") || !strings.Contains(refused.stderr, branch) || startEventCount(t, f.workspace) != before+1 {
					t.Fatalf("hand-off raced withdrawal: %#v", refused)
				}
			}
			before := startEventCount(t, f.workspace)
			planned, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--epic", epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
			entry := planned["queue"].([]any)[0].(map[string]any)
			if planned["task"] != nil || planned["hold"] != nil || entry["run_state"] != state || entry["target"].(map[string]any)["branch"] != branch {
				t.Fatalf("stopped run lost its target or offered work: %v", planned)
			}
			for _, command := range []commandExecutionResult{
				f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "resume-start"),
				f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"),
				runEpicTargetHandoff(t, f, func(context.Context, []string, []string) github.Result {
					t.Fatal("stopped run contacted GitHub")
					return github.Result{}
				}, handoff...),
			} {
				if command.err == nil || !strings.Contains(command.stderr, state) || !strings.Contains(command.stderr, branch) {
					t.Fatalf("stopped run escaped to ordinary work: %#v", command)
				}
			}
			if startEventCount(t, f.workspace) != before {
				t.Fatal("stopped run recorded new work")
			}
		})
	}
}

func TestPreApprovalRehearsalMovedTaskRetainsTarget(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approval: %#v", approved)
	}
	claimed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--epic", epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold := claimed["hold"].(map[string]any)["id"].(string)
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Destination epic", "--scheduling", "prioritised", "--actor", "human:mark", "--idempotency-key", "destination"), "issue.create")
	destination := created["issue"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "issue", "move", task, "--epic", destination, "--actor", "human:mark", "--reason", "Changed plan", "--idempotency-key", "move"), "issue.move")
	approveTestEpic(t, f, destination)
	linked := *f
	linked.workspace = gittest.AddWorktree(t, f.workspace)
	for _, worktree := range []*statusFixture{f, &linked} {
		planned, _ := lifecycleResult(t, worktree.run("--json", "next", "--epic", destination), "next.get")
		entry := planned["queue"].([]any)[0].(map[string]any)
		if planned["task"] != nil || entry["id"] != task || entry["run_state"] != "paused" || entry["target"].(map[string]any)["branch"] != "epic/"+epic {
			t.Fatalf("moving a signed task escaped the run: %v", planned)
		}
	}
	refused := f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start")
	if refused.err == nil || !strings.Contains(refused.stderr, "epic/"+epic) {
		t.Fatalf("moved signed task started: %#v", refused)
	}
}
