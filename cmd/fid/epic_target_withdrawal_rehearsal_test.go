//go:build fid_epic_rehearsal

package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
)

// Older work can have a hold, start, hand-off and reviews without a run
// receipt. The signed membership must remain authoritative after withdrawal.
func TestPreApprovalRehearsalUnboundWorkWithdrawn(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"unclaimed", "claim", "start", "rework", "merge-record", "done", "done-clock-reversal"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			assertUnboundWorkWithdrawn(t, stage)
		})
	}
}

func assertUnboundWorkWithdrawn(t *testing.T, stage string) {
	t.Helper()
	clockReversal := stage == "done-clock-reversal"
	if clockReversal {
		stage = "done"
	}
	lane, path := "routine", "notes.md"
	if stage == "rework" {
		lane, path = "standard", "work.go"
	}
	f, epic, task := preApprovalFixtureWithTask(t, "sequential", `[".fid.toml"]`, "", "human:mark", lane)
	configureEpicTargetMerge(t, f)
	// Install the current policy snapshot before any work is approved. A
	// no-work claim can still record this snapshot on its first invocation.
	empty, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--epic", epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	assertNoRunReviewWork(t, empty)
	approveTestEpic(t, f, epic)
	// Leave room for a one-second reversal even at the UTC day boundary.
	now := f.clock().UTC().Truncate(time.Minute).Add(time.Minute + time.Second)
	f.clock = func() time.Time { return now }
	var hold, handoff string
	if stage == "claim" {
		hold = claimReportTask(t, f, epic, task)
	} else if stage != "unclaimed" {
		hold = reportStart(t, f, epic, task)
	}
	head := reportCommit(t, f, path)
	url := "https://github.com/example/practice/pull/63"
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: url, HeadSHA: head, BaseRef: "trunk"}}
	if stage == "rework" || stage == "merge-record" || stage == "done" {
		handed, _ := lifecycleResult(t, f.run("--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "ordinary-handoff", "--pr", url), "task.handoff")
		handoff, facts.PR.BaseSHA = handed["handoff_id"].(string), handed["base"].(string)
		if stage == "rework" {
			in := reviewInput()
			in["verdict"] = "CHANGES"
			in["findings"] = []any{reviewFinding("major")}
			lifecycleResult(t, recordReviewTask(t, f, in, "ordinary-changes", "agent:reviewer", task), "review.record")
		} else {
			judge := judgeInput("MERGE")
			delete(judge, "lane_raise")
			lifecycleResult(t, recordReviewTask(t, f, judge, "ordinary-judge", "agent:sol-judge", task), "review.record")
			shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			if shown["merge_readiness"].(map[string]any)["ready"] != true {
				t.Fatalf("ordinary work must be ready before pre-approval: %v", shown)
			}
			markTargetMerged(t, f, &facts, head)
		}
	}
	run := approveWithdrawalTestRun(t, f, epic)
	branch := "epic/" + epic
	before := startEventCount(t, f.workspace)
	if stage == "merge-record" {
		assertRunRefusal(t, f.run(ordinaryMergeArgs(task, handoff, head)...), branch)
	} else if stage == "done" {
		assertRunRefusal(t, runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher"), branch)
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("active run admitted an ordinary merge or completion")
	}
	if clockReversal {
		now = now.Add(-time.Second)
	}
	withdrawTestRun(t, f, epic)
	now = now.Add(time.Minute)
	assertWithdrawnRunTarget(t, f, task, run)
	linked := *f
	linked.workspace = gittest.AddWorktree(t, f.workspace)
	before = startEventCount(t, f.workspace)
	for _, worktree := range []*statusFixture{f, &linked} {
		claimed, _ := lifecycleResult(t, worktree.run("--json", "next", "--claim", "--epic", epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
		assertNoRunReviewWork(t, claimed)
	}
	if stage == "claim" || stage == "start" {
		assertRunRefusal(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "withdrawn-start"), branch)
		assertRunRefusal(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "withdrawn-check"), branch)
		assertRunRefusal(t, runEpicTargetHandoff(t, f, unexpectedWithdrawalGitHub(t), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "withdrawn-handoff", "--pr", url), branch)
	}
	assertRunCannotFinish(t, &linked, task, handoff, branch, facts)
	if startEventCount(t, f.workspace) != before {
		t.Fatal("withdrawn run admitted ordinary work")
	}
}

func approveWithdrawalTestRun(t *testing.T, f *statusFixture, epic string) map[string]any {
	t.Helper()
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approval: %#v", approved)
	}
	return decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)
}

func withdrawTestRun(t *testing.T, f *statusFixture, epic string) {
	t.Helper()
	lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop run"), "epic.withdraw")
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild after withdrawal: %#v", rebuilt)
	}
}

func assertWithdrawnRunTarget(t *testing.T, f *statusFixture, task string, run map[string]any) {
	t.Helper()
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	if target, ok := shown["target"].(map[string]any); !ok || target["run_id"] != run["id"] || target["branch"] != run["branch"] {
		t.Errorf("withdrawn task lost its target: %v", shown["target"])
	}
	if readiness, ok := shown["merge_readiness"].(map[string]any); ok && readiness["ready"] != false {
		t.Errorf("withdrawn task is ready for ordinary merge: %v", readiness)
	}
}

func ordinaryMergeArgs(task, handoff, head string) []string {
	return []string{"--json", "merge", "record", task, "--handoff", handoff, "--head", head, "--attempt", "ordinary-attempt", "--actor", "agent:merger"}
}

func assertRunCannotFinish(t *testing.T, f *statusFixture, task, handoff, branch string, facts doneeval.GitHubFacts) {
	t.Helper()
	before := startEventCount(t, f.workspace)
	assertRunRefusal(t, f.run(ordinaryMergeArgs(task, handoff, facts.PR.HeadSHA)...), branch)
	assertRunRefusal(t, runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher"), branch)
	if startEventCount(t, f.workspace) != before {
		t.Fatal("recorded an ordinary merge or completion for withdrawn work")
	}
}

func assertRunRefusal(t *testing.T, got commandExecutionResult, branch string) {
	t.Helper()
	if got.err == nil || !strings.Contains(got.stderr, branch) {
		t.Errorf("ordinary route must be refused naming %s: %#v", branch, got)
	}
}

func unexpectedWithdrawalGitHub(t *testing.T) github.Runner {
	t.Helper()
	return func(context.Context, []string, []string) github.Result {
		t.Fatal("withdrawn run contacted GitHub")
		return github.Result{}
	}
}

// A person's later takeover can establish ordinary work for an unbound task.
// Journal order proves this even with equal or reversed timestamps.
func TestPreApprovalRehearsalWithdrawalClaimBoundary(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		delay     time.Duration
		bound     bool
		ordinary  bool
		secondRun bool
	}{
		{name: "same-second", ordinary: true},
		{name: "later-claim", delay: time.Minute, ordinary: true},
		{name: "later-claim-clock-reversed", delay: -time.Second, ordinary: true},
		{name: "bound-later-claim", delay: time.Minute, bound: true},
		{name: "later-claim-second-run", delay: time.Minute, secondRun: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			configureEpicTargetMerge(t, f)
			approveTestEpic(t, f, epic)
			now := f.clock().UTC().Truncate(time.Minute).Add(time.Minute + time.Second)
			f.clock = func() time.Time { return now }
			run := approveWithdrawalTestRun(t, f, epic)
			if tc.bound {
				claimReportTask(t, f, epic, task)
			}
			withdrawTestRun(t, f, epic)
			now = now.Add(tc.delay)
			taken, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--reason", "New work after withdrawal"), "task.takeover")
			hold := taken["hold_id"].(string)
			if tc.secondRun {
				now = now.Add(time.Minute)
				run = approveWithdrawalTestRun(t, f, epic)
				withdrawTestRun(t, f, epic)
			}
			if rebuilt := f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild after takeover: %#v", rebuilt)
			}
			startArgs := []string{"--json", "start", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "new-start"}
			if tc.name == "later-claim" {
				// Missing derived evidence cannot prove a later claim.
				// A rebuild must recover that proof from the journal.
				startSQL(t, f, `DELETE FROM projection_epic_work_order WHERE kind='withdrawal'`)
				assertWithdrawnRunTarget(t, f, task, run)
				before := startEventCount(t, f.workspace)
				assertRunRefusal(t, f.run(startArgs...), "epic/"+epic)
				if startEventCount(t, f.workspace) != before {
					t.Fatal("missing order evidence admitted an ordinary start")
				}
				if rebuilt := f.run("rebuild"); rebuilt.err != nil {
					t.Fatalf("rebuild order evidence: %#v", rebuilt)
				}
				// Simulate opening the projection installed from main
				// before the order index existed. Reading must rebuild
				// the order from the journal, including the later hold.
				startSQL(t, f, `DROP TRIGGER project_epic_work_claim;
					DROP TRIGGER project_epic_work_withdrawal;
					DROP TABLE projection_epic_work_order;
					UPDATE schema_migrations SET version=58;
					UPDATE projection_meta SET projection_schema_version=41`)
				shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
				if shown["target"] != nil {
					t.Fatalf("upgraded projection lost the later claim: %v", shown)
				}
			}
			start := f.run(startArgs...)
			if tc.ordinary {
				started, _ := lifecycleResult(t, start, "task.start")
				shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
				if started["target"] != nil || shown["target"] != nil {
					t.Fatalf("new ordinary claim acquired the withdrawn target: %v / %v", started, shown)
				}
				head := reportCommit(t, f, "notes.md")
				url := "https://github.com/example/practice/pull/63"
				handed, _ := lifecycleResult(t, f.run("--json", "handoff", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "new-handoff", "--pr", url), "task.handoff")
				judge := judgeInput("MERGE")
				delete(judge, "lane_raise")
				lifecycleResult(t, recordReviewTask(t, f, judge, "new-judge", "agent:sol-judge", task), "review.record")
				if handed["target"] != nil {
					t.Fatalf("ordinary hand-off acquired the withdrawn target: %v", handed)
				}
				intent, _ := lifecycleResult(t, f.run(ordinaryMergeArgs(task, handed["handoff_id"].(string), head)...), "merge.record")
				facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: url, HeadSHA: head, BaseSHA: handed["base"].(string), BaseRef: "trunk"}}
				markTargetMerged(t, f, &facts, head)
				lifecycleResult(t, f.run("--json", "merge", "finish", intent["id"].(string), "--actor", "agent:merger", "--outcome", "merged", "--merge-commit", facts.PR.MergeCommit), "merge.finish")
				finished, _ := lifecycleResult(t, runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher"), "task.done")
				if finished["status"] != "done" {
					t.Fatalf("ordinary completion after a new claim: %v", finished)
				}
				if rebuilt := f.run("rebuild"); rebuilt.err != nil {
					t.Fatalf("rebuild after ordinary completion: %#v", rebuilt)
				}
				shown, _ = lifecycleResult(t, f.run("--json", "show", task), "issue.show")
				if shown["target"] != nil || shown["issue"].(map[string]any)["status"] != "done" {
					t.Fatalf("ordinary work changed after rebuild: %v", shown)
				}
				archive := filepath.Join(t.TempDir(), "later-claim.zip")
				lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
				assertImportedOrdinaryClaim(t, archive, task)
				if tc.name == "later-claim" {
					// The same canonical Events were valid in all older
					// archive profiles before the derived order existed.
					for _, schema := range []int{56, 57, 58} {
						assertImportedOrdinaryClaim(t, archiveWithProjectionSchema(t, archive, schema), task)
					}
				}
				return
			}
			assertWithdrawnRunTarget(t, f, task, run)
			assertRunRefusal(t, start, "epic/"+epic)
		})
	}
}

// A takeover creates a real builder hold without writing a task.run-bound
// receipt. Renewing the same hold after withdrawal does not make it new work.
func TestPreApprovalRehearsalWithdrawnTakeoverHeartbeat(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		adjustment time.Duration
	}{
		{"same-second", 0},
		{"clock-reversal", -time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertWithdrawnTakeoverHeartbeat(t, tc.adjustment)
		})
	}
}

func assertWithdrawnTakeoverHeartbeat(t *testing.T, adjustment time.Duration) {
	t.Helper()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	configureEpicTargetMerge(t, f)
	approveTestEpic(t, f, epic)
	now := f.clock().UTC().Truncate(time.Minute).Add(time.Minute + time.Second)
	f.clock = func() time.Time { return now }
	run := approveWithdrawalTestRun(t, f, epic)
	claimed, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--reason", "Build under pre-approval"), "task.takeover")
	hold := claimed["hold_id"].(string)
	now = now.Add(adjustment)
	withdrawTestRun(t, f, epic)
	assertWithdrawnRunTarget(t, f, task, run)
	now = now.Add(time.Minute)
	lifecycleResult(t, f.run("--json", "heartbeat", "--hold", hold, "--actor", "human:mark"), "hold.heartbeat")
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild after heartbeat: %#v", rebuilt)
	}
	assertWithdrawnRunTarget(t, f, task, run)
	branch := "epic/" + epic
	before := startEventCount(t, f.workspace)
	assertRunRefusal(t, f.run("--json", "start", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "withdrawn-start"), branch)
	assertRunRefusal(t, f.run("--json", "check", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "withdrawn-check"), branch)
	url := "https://github.com/example/practice/pull/63"
	assertRunRefusal(t, runEpicTargetHandoff(t, f, unexpectedWithdrawalGitHub(t), "--json", "handoff", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "withdrawn-handoff", "--pr", url), branch)
	head := reportCommit(t, f, "notes.md")
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: url, HeadSHA: head, BaseRef: "trunk"}}
	assertRunCannotFinish(t, f, task, "HOF-abcdef", branch, facts)
	if startEventCount(t, f.workspace) != before {
		t.Fatal("withdrawn takeover recorded new work after heartbeat")
	}
}
