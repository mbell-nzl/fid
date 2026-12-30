//go:build fid_epic_rehearsal

package main

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
)

// A takeover preserves the task's review state. A builder claim must be
// able to bind that state to the run, even if the takeover hold has lapsed.
func TestPreApprovalRehearsalReviewTakeoverRetainsTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		expire bool
	}{
		{"live", false},
		{"expired", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertReviewTakeoverRetainsTarget(t, tc.expire)
		})
	}
}

func assertReviewTakeoverRetainsTarget(t *testing.T, expire bool) {
	t.Helper()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	configureEpicTargetMerge(t, f)
	approveTestEpic(t, f, epic)
	now := f.clock().UTC().Truncate(time.Second)
	f.clock = func() time.Time { return now }
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "notes.md")
	url := "https://github.com/example/practice/pull/63"
	handed, _ := lifecycleResult(t, f.run("--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", url), "task.handoff")
	run := approveWithdrawalTestRun(t, f, epic)
	taken, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--reason", "Resume under pre-approval"), "task.takeover")
	takeoverHold := taken["hold_id"].(string)
	if expire {
		now = now.Add(2 * time.Hour)
	}
	before, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	preview, _ := lifecycleResult(t, f.run("--json", "next", "--epic", epic, "--actor", "human:mark"), "next.get")
	if preview["kind"] != "resume" || preview["task"].(map[string]any)["id"] != task {
		t.Fatalf("takeover failed to offer builder resume: %v", preview)
	}
	args := []string{"--json", "next", "--claim", "--epic", epic, "--actor", "human:mark", "--model", "codex/gpt-6.1-sol"}
	claimed, _ := lifecycleResult(t, f.run(args...), "next.claim")
	claimedHold := claimed["hold"].(map[string]any)
	if claimed["kind"] != "resume" || claimed["task"].(map[string]any)["status"] != "in_review" || claimed["target"].(map[string]any)["run_id"] != run["id"] || claimed["target"].(map[string]any)["branch"] != run["branch"] {
		t.Fatalf("takeover resume lost its state or run: %v", claimed)
	}
	if expire {
		if claimedHold["id"] == takeoverHold || claimedHold["replaces"] != takeoverHold {
			t.Fatalf("expired takeover not replaced: %v", claimedHold)
		}
	} else if claimedHold["id"] != takeoverHold {
		t.Fatalf("live takeover not reused: %v", claimedHold)
	}
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild after takeover claim: %#v", rebuilt)
	}
	retried, _ := lifecycleResult(t, f.run(args...), "next.claim")
	if !reflect.DeepEqual(retried["hold"], claimed["hold"]) || !reflect.DeepEqual(retried["target"], claimed["target"]) {
		t.Fatalf("rebuild changed takeover claim: %v / %v", claimed, retried)
	}
	after, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	if !reflect.DeepEqual(before["approved_brief"], after["approved_brief"]) || !reflect.DeepEqual(before["issue"], after["issue"]) {
		t.Fatalf("claim changed the reviewed task: %v / %v", before, after)
	}
	events := startEventCount(t, f.workspace)
	start := f.run("--json", "start", "--hold", claimedHold["id"].(string), "--actor", "human:mark", "--idempotency-key", "reviewed-start")
	if start.err == nil || !strings.Contains(start.stderr, "transition-not-permitted") || startEventCount(t, f.workspace) != events {
		t.Fatalf("claim admission permitted an actual start from review: %#v", start)
	}
	withdrawTestRun(t, f, epic)
	assertWithdrawnRunTarget(t, f, task, run)
	// Expiry after withdrawal must not turn this resume into a new hold.
	now = now.Add(2 * time.Hour)
	events = startEventCount(t, f.workspace)
	refused, _ := lifecycleResult(t, f.run(args...), "next.claim")
	assertNoRunReviewWork(t, refused)
	if startEventCount(t, f.workspace) != events {
		t.Fatal("withdrawn work recorded a replacement hold")
	}
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: url, HeadSHA: head, BaseSHA: handed["base"].(string), BaseRef: "trunk"}}
	markTargetMerged(t, f, &facts, head)
	assertRunCannotFinish(t, f, task, handed["handoff_id"].(string), run["branch"].(string), facts)
	archive := filepath.Join(t.TempDir(), "review-takeover.zip")
	lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
	imported := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported, "--json", "export", "import", archive, "--repository", imported, "--idempotency-key", "import-review-takeover"), "export.import")
	shown, _ := lifecycleResult(t, executeCommandForTest(imported, "--json", "show", task), "issue.show")
	if !reflect.DeepEqual(shown["target"], claimed["target"]) || shown["issue"].(map[string]any)["status"] != "in_review" {
		t.Fatalf("import changed reviewed task and run binding: %v", shown)
	}
	assertClaimBindingReplayRefusesWrongReceipt(t, imported, run["branch"].(string))
}

func TestPreApprovalRehearsalReapprovalCoversLapsedSingleAcceptance(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixtureWithTask(t, "sequential", `[".fid.toml"]`, "", "agent:planner", "routine")
	configureEpicTargetMerge(t, f)
	acceptDecision(t, f, task)
	approveWithdrawalTestRun(t, f, epic)
	addPlanCriterion(t, f, task, "A changed requirement", 1)
	if item := selectionItem(t, f, "accept"); !strings.Contains(fmt.Sprint(item), "A changed requirement") {
		t.Fatalf("paused run hid changed acceptance criteria: %v", item)
	}
	takeover := []string{"--json", "takeover", task, "--actor", "human:mark", "--reason", "Take over approved task"}
	refused := f.run(takeover...)
	assertJSONFailureCode(t, refused.stderr, "task.takeover", "transition-not-permitted")
	if !strings.Contains(refused.stderr, "task-accepted") {
		t.Fatal(refused)
	}
	reapproved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if reapproved.err != nil {
		t.Fatalf("re-approval: %#v", reapproved)
	}
	approval := decodeCanonicalResult(t, reapproved.stdout)["reapproval"].(map[string]any)["id"].(string)
	before := startEventCount(t, f.workspace)
	if got := acceptDecision(t, f, task); got != approval || startEventCount(t, f.workspace) != before {
		t.Fatalf("current run acceptance = %s, want %s without writing", got, approval)
	}
	if item := selectionItem(t, f, "accept"); item != nil {
		t.Fatalf("current run still needs individual acceptance: %v", item)
	}
	taken, _ := lifecycleResult(t, f.run(takeover...), "task.takeover")
	hold := taken["hold_id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "start-reapproved"), "task.start")
	assertStartedAcceptance(t, f, task, approval)
}

func TestPreApprovalRehearsalReapprovalCoversLapsedSubtask(t *testing.T) {
	t.Parallel()
	for _, withdraw := range []bool{false, true} {
		t.Run(fmt.Sprintf("withdraw=%t", withdraw), func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			subtask := createAcceptanceTask(t, f, "agent:planner", "subtask", task)
			first := acceptDecision(t, f, subtask)
			run := approveWithdrawalTestRun(t, f, epic)
			addPlanCriterion(t, f, subtask, "Changed subtask requirement", 1)
			start := []string{"--json", "issue", "transition", subtask, "--to", "in_progress", "--actor", "agent:builder", "--idempotency-key", "subtask-start"}
			assertLapsedRunSubtask(t, f, subtask, start)
			assertPreApprovalPermission(t, f, epic, run["id"].(string), "paused", subtask+" criteria changed")

			reapproved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if reapproved.err != nil {
				t.Fatalf("re-approval: %#v", reapproved)
			}
			assertPreApprovalPermission(t, f, epic, run["id"].(string), "current")
			approval := decodeCanonicalResult(t, reapproved.stdout)["reapproval"].(map[string]any)["id"].(string)
			before := startEventCount(t, f.workspace)
			if got := acceptDecision(t, f, subtask); got != approval || startEventCount(t, f.workspace) != before {
				t.Fatalf("current run subtask acceptance = %s, want %s without writing", got, approval)
			}
			if item := selectionItem(t, f, "accept"); item != nil {
				t.Fatalf("current run still needs subtask acceptance: %v", item)
			}
			if withdraw {
				withdrawTestRun(t, f, epic)
				assertLapsedRunSubtask(t, f, subtask, start)
				return
			}
			if rebuilt := f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild after re-approval: %#v", rebuilt)
			}
			if item := selectionItem(t, f, "accept"); item != nil {
				t.Fatalf("replayed run still needs subtask acceptance: %v", item)
			}
			lifecycleResult(t, f.run(start...), "issue.transition")
			assertAcceptanceHistory(t, f, subtask, first)
		})
	}
}

func assertLapsedRunSubtask(t *testing.T, f *statusFixture, subtask string, start []string) {
	t.Helper()
	if item := selectionItem(t, f, "accept"); !strings.Contains(fmt.Sprint(item), subtask) || !strings.Contains(fmt.Sprint(item), "Changed subtask requirement") {
		t.Fatalf("missing changed subtask requirement: %v", item)
	}
	before := startEventCount(t, f.workspace)
	refused := f.run(start...)
	assertJSONFailureCode(t, refused.stderr, "issue.transition", "transition-not-permitted")
	if !strings.Contains(refused.stderr, "task-accepted") || startEventCount(t, f.workspace) != before {
		t.Fatalf("subtask start refusal = %#v", refused)
	}
}
