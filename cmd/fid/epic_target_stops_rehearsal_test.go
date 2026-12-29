//go:build fid_epic_rehearsal

package main

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/reviewwork"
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
			checked := f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check")
			assertJSONFailureCode(t, checked.stderr, "check.execute", "transition-not-permitted")
			failure := decodeCommandJSONStructure(t, checked.stderr).(map[string]any)["error"].(map[string]any)
			if failure["category"] != "precondition" || !sameJSONMap(failure["subject"].(map[string]any), map[string]any{"type": "issue", "id": task}) {
				t.Fatalf("stopped check failure = %v", failure)
			}
			for _, command := range []commandExecutionResult{
				f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "resume-start"),
				checked,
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
			if state == "withdrawn" {
				q, err := reviewwork.OpenProjection(f.workspace)
				if err != nil {
					t.Fatal(err)
				}
				_, err = q.Exec(`UPDATE epic_run_withdrawals SET record_json='{"run_id":1}' WHERE epic_run_id=?`, run["id"])
				_ = q.Close()
				if err != nil {
					t.Fatal(err)
				}
				failed := f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "unreadable-withdrawal")
				assertJSONFailureCode(t, failed.stderr, "check.execute", "internal-error")
				if failed.err == nil || !strings.Contains(failed.stderr, "cannot unmarshal") || startEventCount(t, f.workspace) != before {
					t.Fatalf("unexpected run lookup failure = %#v", failed)
				}
			}
		})
	}
}

func TestPreApprovalRehearsalResumedTaskRetainsTarget(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	ordinary, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approval: %#v", approved)
	}
	run := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)
	branch := "epic/" + epic
	preview, _ := lifecycleResult(t, f.run("--json", "next", "--epic", epic), "next.get")
	if preview["kind"] != "resume" || preview["task"].(map[string]any)["id"] != task || preview["target"].(map[string]any)["run_id"] != run["id"] {
		t.Fatalf("resume did not offer the run: %v", preview)
	}
	// Exercise direct start on the pre-existing hold without claiming again;
	// claiming already-started work has its own binding regression.
	args := []string{"--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "resume-start"}
	first := f.run(args...)
	started, _ := lifecycleResult(t, first, "task.start")
	if target := started["target"].(map[string]any); target["run_id"] != run["id"] || target["branch"] != branch {
		t.Fatalf("resume start lost target: %v", started)
	}
	beforeRepeat := startEventCount(t, f.workspace)
	repeated, event := lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repeat-resume"), "task.start")
	if !reflect.DeepEqual(repeated, started) || event != nil || startEventCount(t, f.workspace) != beforeRepeat {
		t.Fatalf("already bound resume wrote another event: %v, %v", repeated, event)
	}
	head := reportCommit(t, f, "notes.md")
	lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop before first run check"), "epic.withdraw")
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	before := startEventCount(t, f.workspace)
	refused := f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check")
	if refused.err == nil || !strings.Contains(refused.stderr, branch) || !strings.Contains(refused.stderr, "withdrawn") {
		t.Fatalf("resumed run check escaped to ordinary work: %#v", refused)
	}
	linked := *f
	linked.workspace = gittest.AddWorktree(t, f.workspace)
	for _, worktree := range []*statusFixture{f, &linked} {
		shown, _ := lifecycleResult(t, worktree.run("--json", "show", task), "issue.show")
		if target := shown["target"].(map[string]any); target["run_id"] != run["id"] || target["branch"] != branch || shown["issue"].(map[string]any)["revision"] != ordinary["issue"].(map[string]any)["revision"] {
			t.Fatalf("resumed work lost target or changed revision: %v", shown)
		}
		if !reflect.DeepEqual(shown["approved_brief"], ordinary["approved_brief"]) {
			t.Fatalf("resume changed the first start's approved brief: %v", shown)
		}
		planned, _ := lifecycleResult(t, worktree.run("--json", "next", "--epic", epic), "next.get")
		entry := planned["queue"].([]any)[0].(map[string]any)
		if planned["task"] != nil || entry["run_state"] != "withdrawn" || entry["target"].(map[string]any)["branch"] != branch {
			t.Fatalf("withdrawn resumed task offered by next: %v", planned)
		}
		pr := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseRef: "trunk"}}
		for _, command := range []commandExecutionResult{
			worktree.run("--json", "merge", "record", task, "--handoff", "HOF-abcdef", "--head", head, "--attempt", "ordinary-attempt", "--actor", "agent:merger"),
			runDone(t, worktree, doneRunner(t, pr, nil), "--json", "done", task, "--actor", "agent:finisher"),
		} {
			if command.err == nil || !strings.Contains(command.stderr, branch) {
				t.Fatalf("withdrawn run escaped to default: %#v", command)
			}
		}
	}
	refused = runEpicTargetHandoff(t, f, func(context.Context, []string, []string) github.Result {
		t.Fatal("withdrawn run contacted GitHub")
		return github.Result{}
	}, "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", "https://github.com/example/practice/pull/63")
	if refused.err == nil || !strings.Contains(refused.stderr, branch) || !strings.Contains(refused.stderr, "withdrawn") {
		t.Fatalf("resumed run hand-off escaped to ordinary work: %#v", refused)
	}
	if retry := f.run(args...); retry.err != nil || retry.stdout != first.stdout {
		t.Fatalf("resumed start retry = %#v, want original receipt", retry)
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("withdrawn run recorded new work")
	}
	archive := filepath.Join(t.TempDir(), "resumed-target.zip")
	lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
	imported := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported, "--json", "export", "import", archive, "--repository", imported, "--idempotency-key", "import-target"), "export.import")
	shown, _ := lifecycleResult(t, executeCommandForTest(imported, "--json", "show", task), "issue.show")
	if target := shown["target"].(map[string]any); target["run_id"] != run["id"] || target["branch"] != branch {
		t.Fatalf("import lost the withdrawn resumed task's target: %v", shown)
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
