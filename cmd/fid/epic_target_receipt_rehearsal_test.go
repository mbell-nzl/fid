//go:build fid_epic_rehearsal

package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
)

func TestPreApprovalRehearsalSoleRunReceiptRetainsTarget(t *testing.T) {
	t.Parallel()
	for _, binding := range []string{"check", "handoff-only", "handoff"} {
		t.Run(binding, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			configureEpicTargetMerge(t, f)
			approveTestEpic(t, f, epic)
			hold := reportStart(t, f, epic, task)
			head := reportCommit(t, f, "notes.md")
			approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if approved.err != nil {
				t.Fatalf("pre-approval: %#v", approved)
			}
			run := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)
			branch := "epic/" + epic
			facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: run["base"].(map[string]any)["commit"].(string), BaseRef: branch}}
			args := []string{"--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", facts.PR.URL}
			// Keep the ordinary hold. No claim or start under pre-approval can
			// record its target before the sole run receipt below.
			var receipt map[string]any
			if binding == "check" {
				receipt, _ = lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "run-check"), "check.execute")
				if len(receipt["checks"].([]any)) != 0 {
					t.Fatalf("expected an empty check receipt: %v", receipt)
				}
			} else {
				receipt, _ = lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), args...), "task.handoff")
				if binding == "handoff" {
					judge := judgeInput("MERGE")
					delete(judge, "lane_raise")
					lifecycleResult(t, recordReviewTask(t, f, judge, "judge", "agent:sol-judge", task), "review.record")
				}
			}
			if target, ok := receipt["target"].(map[string]any); !ok || target["run_id"] != run["id"] || target["branch"] != branch {
				t.Fatalf("sole run receipt lacks its target: %v", receipt)
			}
			lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop run"), "epic.withdraw")
			if rebuilt := f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			if target, ok := shown["target"].(map[string]any); !ok || target["run_id"] != run["id"] || target["branch"] != branch {
				t.Errorf("withdrawn task lost its sole run receipt target: %v", shown["target"])
			}
			before := startEventCount(t, f.workspace)
			var refused commandExecutionResult
			if binding == "check" {
				refused = runEpicTargetHandoff(t, f, func(context.Context, []string, []string) github.Result {
					t.Fatal("withdrawn run contacted GitHub")
					return github.Result{}
				}, args...)
			} else {
				refused = f.run("--json", "merge", "record", task, "--handoff", receipt["handoff_id"].(string), "--head", head, "--attempt", "ordinary-attempt", "--actor", "agent:merger")
			}
			if refused.err == nil || !strings.Contains(refused.stderr, branch) || startEventCount(t, f.workspace) != before {
				t.Fatalf("withdrawn %s receipt allowed the ordinary route: %#v", binding, refused)
			}
			handoff := "HOF-abcdef"
			if binding != "check" {
				handoff = receipt["handoff_id"].(string)
			}
			facts.PR.BaseRef = "trunk"
			markTargetMerged(t, f, &facts, head)
			assertRunCannotFinish(t, f, task, handoff, branch, facts)
			// A later claim exempts only work without a run receipt. This
			// keeps the receipt itself necessary despite the plan fallback.
			later := f.clock().Add(time.Minute)
			f.clock = func() time.Time { return later }
			lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--reason", "Inspect withdrawn work"), "task.takeover")
			if rebuilt := f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild after takeover: %#v", rebuilt)
			}
			assertWithdrawnRunTarget(t, f, task, run)
		})
	}
}
