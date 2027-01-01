//go:build fid_epic_rehearsal

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

// These are the original, exact CI-return arguments a loop can retry after
// lock-unavailable. The changed ledger must refuse the write even when the
// caller did not re-read status. Admission must also reject the delayed event.
func TestPreApprovalRehearsalCIReturnRechecksRun(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"HOLD", "withdrawn", "replaced", "plan changed", "policy changed", "current"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, false)
			const link = "https://github.com/example/practice/actions/runs/123/job/456"
			failure := mergerecord.CIFailure{HandoffID: m.request.HandoffID, Head: m.request.Head, Check: "quality", RunID: 123, Attempt: 1, URL: link}
			handoff := commandResultFields(t, m.f, "show", m.task)["handoff"].(map[string]any)
			args := ciFailureArgs(m.task, handoff, "agent:loop", "quality", "1", link)
			if err := dryRunEpicCIReturn(t, m, failure); err != nil {
				t.Fatalf("current hand-off cannot return: %v", err)
			}
			wantState := "in_review"
			switch change {
			case "HOLD":
				m.recordJudge(t, "HOLD")
				wantState = "in_progress"
			case "withdrawn":
				withdrawTestRun(t, m.f, m.epic)
			case "replaced":
				withdrawTestRun(t, m.f, m.epic)
				approveWithdrawalTestRun(t, m.f, m.epic)
			case "plan changed":
				addPlanCriterion(t, m.f, m.task, "Changed criterion", 1)
			case "policy changed":
				m.changeDefaultPolicy(t, func(raw string) string {
					return strings.Replace(raw, `"protected/**"`, `"protected/**", "other/**"`, 1)
				})
			case "current":
				result, _ := lifecycleResult(t, m.f.run(args...), "rework.ci-failure")
				if result["returned"] != true {
					t.Fatalf("current hand-off did not return: %v", result)
				}
				if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
					t.Fatalf("rebuild: %#v", rebuilt)
				}
				assertEpicTaskState(t, m.f.workspace, m.task, "in_progress")
				return
			}
			if err := dryRunEpicCIReturn(t, m, failure); err == nil && change != "policy changed" {
				t.Error("journal admitted a stale CI return")
			}
			assertCIReturnRefused(t, m.f, args, "transition-not-permitted", "")
			assertEpicTaskState(t, m.f.workspace, m.task, wantState)
		})
	}
}

// The builder should receive the same exact failure on observation, claim
// and resume, including after the projection has been rebuilt.
func TestPreApprovalRehearsalCIReturnBuilderContext(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, false)
	const link = "https://github.com/example/practice/actions/runs/123/job/456"
	handoff := commandResultFields(t, m.f, "show", m.task)["handoff"].(map[string]any)
	result, _ := lifecycleResult(t, m.f.run(ciFailureArgs(m.task, handoff, "agent:loop", "quality", "2", link)...), "rework.ci-failure")
	if result["returned"] != true {
		t.Fatalf("CI failure did not return the task: %v", result)
	}
	assertContext := func(kind string, args ...string) map[string]any {
		t.Helper()
		work := commandResultFields(t, m.f, append([]string{"next", "--actor", "agent:builder"}, args...)...)
		target, ok := work["target"].(map[string]any)
		if work["kind"] != kind || !ok || target["run_id"] != m.request.Target.RunID ||
			target["branch"] != m.request.Target.Branch || work["task"].(map[string]any)["id"] != m.task {
			t.Fatalf("expected %s for the run task: %v", kind, work)
		}
		failure, ok := work["ci_failure"].(map[string]any)
		if !ok || failure["handoff_id"] != handoff["id"] || failure["head"] != handoff["head"] ||
			failure["check"] != "quality" || failure["run_id"] != float64(123) ||
			failure["attempt"] != float64(2) || failure["url"] != link {
			t.Fatalf("%s lacks exact CI failure context: %v", kind, failure)
		}
		if work["rework"] != nil {
			t.Fatalf("run task received a default branch update: %v", work)
		}
		return work
	}
	assertContext("rework")
	claimed := assertContext("rework", "--claim", "--model", "codex/gpt-6.1-sol")
	hold := claimed["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, m.f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--interrupted", "--reason", "Resume later", "--idempotency-key", "ci-context-park"), "hold.park")
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	assertContext("resume")
	assertContext("resume", "--claim", "--model", "codex/gpt-6.1-sol")
}

// A completed review can be delayed while the loop's review agent runs or
// while the recorder waits for the lock. Neither a new run at the same base
// nor a HOLD on the hand-off may turn CHANGES into a return.
func TestPreApprovalRehearsalReviewRecordRechecksRun(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"HOLD", "withdrawn", "replaced", "plan changed", "policy changed", "current"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, false)
			input := changesInput("primary")
			event := lateReviewEvent(t, m, input)
			if err := epicDryRun(t, m, event); err != nil {
				t.Fatalf("current review event should be admissible: %v", err)
			}
			wantState := "in_review"
			switch change {
			case "HOLD":
				m.recordJudge(t, "HOLD")
				wantState = "in_progress"
			case "withdrawn":
				withdrawTestRun(t, m.f, m.epic)
			case "replaced":
				withdrawTestRun(t, m.f, m.epic)
				approveWithdrawalTestRun(t, m.f, m.epic)
			case "plan changed":
				addPlanCriterion(t, m.f, m.task, "Changed criterion", 1)
			case "policy changed":
				m.changeDefaultPolicy(t, func(raw string) string {
					return strings.Replace(raw, `"protected/**"`, `"protected/**", "other/**"`, 1)
				})
			}
			if change != "current" && change != "policy changed" {
				if err := epicDryRun(t, m, event); err == nil {
					t.Error("journal admitted stale review event")
				}
			}
			before := startEventCount(t, m.f.workspace)
			got := recordReviewTask(t, m.f, input, "late-changes", "agent:reviewer", m.task)
			if change == "current" {
				lifecycleResult(t, got, "review.record")
				assertEpicTaskState(t, m.f.workspace, m.task, "in_progress")
				return
			}
			if got.err == nil || startEventCount(t, m.f.workspace) != before {
				t.Fatalf("stale review recorded a return after %s: %#v", change, got)
			}
			assertEpicTaskState(t, m.f.workspace, m.task, wantState)
		})
	}
}

func TestPreApprovalRehearsalReviewRecordNamesExactHandOff(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	old := m.rehandOffWithClosedMajor(t).Request.HandoffID
	if old == m.request.HandoffID {
		t.Fatal("fixture did not produce a new hand-off")
	}
	input := reviewInput()
	input["reviewer"].(map[string]any)["session_id"] = "delayed-review"
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--json", "review", "record", m.task, "--input", path, "--actor", "agent:reviewer", "--idempotency-key", "delayed-review", "--handoff"}
	before := startEventCount(t, m.f.workspace)
	refused := m.f.run(append(args, old)...)
	if refused.err == nil || !strings.Contains(refused.stderr, "latest hand-off") || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("delayed review was recorded against the replacement: %#v", refused)
	}
	got, _ := lifecycleResult(t, m.f.run(append(args, m.request.HandoffID)...), "review.record")
	if got["round"].(map[string]any)["handoff_id"] != m.request.HandoffID {
		t.Fatalf("review receipt bound to another hand-off: %v", got)
	}
	before = startEventCount(t, m.f.workspace)
	retry := m.f.run(append(args, old)...)
	assertJSONFailureCode(t, retry.stderr, "review.record", "idempotency-conflict")
	if retry.err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatal("changed hand-off reused the review retry key")
	}
}

func TestPreApprovalRehearsalHandoffNamesSelectedRun(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	first := approveWithdrawalTestRun(t, f, epic)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "notes.md")
	withdrawTestRun(t, f, epic)
	second := approveWithdrawalTestRun(t, f, epic)
	if first["id"] == second["id"] {
		t.Fatal("fixture did not replace the run")
	}
	branch := "epic/" + epic
	pr := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: first["base"].(map[string]any)["commit"].(string), BaseRef: branch}}
	args := []string{"--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", pr.PR.URL, "--run-id"}
	before := startEventCount(t, f.workspace)
	refused := runEpicTargetHandoff(t, f, doneRunner(t, pr, nil), append(args, first["id"].(string))...)
	if refused.err == nil || !strings.Contains(refused.stderr, "target changed") || startEventCount(t, f.workspace) != before {
		t.Fatalf("hand-off from previous run was not refused: %#v", refused)
	}
	if state, _ := taskState(t, f, task); state != "in_progress" {
		t.Fatalf("refusal changed task to %s", state)
	}
	ordinary := runEpicTargetHandoff(t, f, doneRunner(t, pr, nil), append(args, "")...)
	if ordinary.err == nil || !strings.Contains(ordinary.stderr, "target changed") || startEventCount(t, f.workspace) != before {
		t.Fatalf("ordinary loop adopted the replacement run: %#v", ordinary)
	}
	got, _ := lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, pr, nil), append(args, second["id"].(string))...), "task.handoff")
	if got["target"].(map[string]any)["run_id"] != second["id"] {
		t.Fatalf("hand-off receipt targets wrong run: %v", got)
	}
	before = startEventCount(t, f.workspace)
	retry := runEpicTargetHandoff(t, f, doneRunner(t, pr, nil), append(args, first["id"].(string))...)
	assertJSONFailureCode(t, retry.stderr, "task.handoff", "idempotency-conflict")
	if retry.err == nil || startEventCount(t, f.workspace) != before {
		t.Fatal("changed run reused the hand-off retry key")
	}
}

func TestPreApprovalRehearsalReviewClaimStopsOnHold(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, false, false, func(raw string) string {
		return strings.Replace(raw, "[lanes.assured]", "[lanes.assured]\nseparate_review = false", 1)
	})
	linked := *m.f
	linked.workspace = gittest.AddWorktree(t, m.f.workspace)
	fp, err := fingerprint.Compute(m.f.workspace, m.request.Base, m.request.Head)
	if err != nil {
		t.Fatal(err)
	}
	now := m.f.clock().UTC().Truncate(time.Second)
	stamp := now.Format(time.RFC3339)
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "review.claimed", CommandName: "next.claim", OccurredAt: now,
		ActorV2:   journal.EventActor{ActorType: "agent", ActorID: "other-reviewer", Producer: "fid-standalone", ProvenanceRef: "test"},
		Aggregate: journal.Aggregate{ID: "RCL-abcabc", Type: "review-claim", Sequence: 1},
		Effects: []journal.Effect{{Op: "insert", Table: "review_claims", PK: map[string]any{"id": "RCL-abcabc"}, Values: map[string]any{
			"task_id": m.task, "handoff_id": m.request.HandoffID, "stream": "separate", "worktree_root": linked.workspace, "worktree_id": project.WorktreeID(linked.workspace),
			"actor": "agent:other-reviewer", "model": "claude/opus-5.5", "since": stamp, "last_heartbeat_at": stamp, "expires_at": now.Add(time.Hour).Format(time.RFC3339), "ended_at": nil, "binding_json": mergeAdmissionJSON(t, fp),
		}}},
	}
	if err := epicDryRun(t, m, event); err != nil {
		t.Fatalf("separate review should be admissible before HOLD: %v", err)
	}
	// The ordinary policy allowed a judge before the run's extra review.
	// Even though the separate review is still due, the first HOLD returns
	// work to the builder and invalidates the pending review reservation.
	m.recordJudge(t, "HOLD")
	assertEpicTaskState(t, m.f.workspace, m.task, "in_progress")
	if err := epicDryRun(t, m, event); err == nil || !strings.Contains(err.Error(), "latest in-review hand-off") {
		t.Errorf("journal did not refuse the stale review reservation: %v", err)
	}
	before := startEventCount(t, m.f.workspace)
	got, _ := lifecycleResult(t, linked.run("--json", "next", "--claim", "--epic", m.epic, "--actor", "agent:other-reviewer", "--model", "claude/opus-5.5"), "next.claim")
	assertNoRunReviewWork(t, got)
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("HOLD allowed a new review reservation")
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_progress")
}

func TestPreApprovalRehearsalUnchangedReviewReturnRechecksRun(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"withdrawn", "replaced", "plan changed", "current"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			changed, _ := lifecycleResult(t, recordReviewTask(t, m.f, changesInput("primary"), "changes", "agent:reviewer", m.task), "review.record")
			round := changed["round"].(map[string]any)["id"].(string)
			hold := claimReportTask(t, m.f, m.epic, m.task)
			lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "recheck"), "check.execute")
			lifecycleResult(t, runEpicTargetHandoff(t, m.f, doneRunner(t, m.facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "rehand", "--pr", m.request.PR), "task.handoff")
			conn, err := reviewwork.OpenProjection(m.f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			h, err := reviewrecord.LatestHandoff(conn, m.task)
			if err != nil {
				t.Fatal(err)
			}
			event, err := journal.ReviewReturnEvent(conn, h, round, "agent:builder", m.f.clock())
			if err != nil {
				t.Fatal(err)
			}
			closeCommandDB(t, conn)
			if err := epicDryRun(t, m, event); err != nil {
				t.Fatalf("valid unchanged review return: %v", err)
			}
			switch change {
			case "withdrawn":
				withdrawTestRun(t, m.f, m.epic)
			case "replaced":
				withdrawTestRun(t, m.f, m.epic)
				approveWithdrawalTestRun(t, m.f, m.epic)
			case "plan changed":
				addPlanCriterion(t, m.f, m.task, "Changed criterion", 1)
			}
			before := startEventCount(t, m.f.workspace)
			got, _ := lifecycleResult(t, m.f.run("--json", "next", "--claim", "--epic", m.epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
			if change == "current" {
				if got["kind"] != "rework" {
					t.Fatalf("current unchanged hand-off did not return: %v", got)
				}
				assertEpicTaskState(t, m.f.workspace, m.task, "in_progress")
				return
			}
			assertNoRunReviewWork(t, got)
			if err := epicDryRun(t, m, event); err == nil {
				t.Error("journal admitted delayed unchanged review return")
			}
			if startEventCount(t, m.f.workspace) != before {
				t.Fatal("stale claim changed ledger")
			}
			assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
		})
	}
}

func TestPreApprovalRehearsalReviewApprovalCannotRecordForEarlierRun(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", false, false, false)
	input := reviewInput()
	event := lateReviewEvent(t, m, input)
	if err := epicDryRun(t, m, event); err != nil {
		t.Fatalf("review before withdrawal: %v", err)
	}
	withdrawTestRun(t, m.f, m.epic)
	approveWithdrawalTestRun(t, m.f, m.epic)
	before := startEventCount(t, m.f.workspace)
	if err := epicDryRun(t, m, event); err == nil {
		t.Error("journal admitted approval for previous run")
	}
	got := recordReviewTask(t, m.f, input, "late-approval", "agent:reviewer", m.task)
	if got.err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("recorded approval for previous run: %#v", got)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
}

// An ordinary loop may have observed a hand-off just before the person
// pre-approved its epic. The old command arguments must not return or review
// that hand-off on behalf of the new run.
func TestPreApprovalRehearsalOrdinaryHandoffCannotAdvanceRun(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixtureWithTask(t, "sequential", `[".fid.toml"]`, "", "human:mark", "standard")
	configureEpicTargetMerge(t, f)
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "work.go")
	pr := "https://github.com/example/practice/pull/63"
	handoffArgs := []string{"--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", pr}
	before := startEventCount(t, f.workspace)
	refused := f.run(append(handoffArgs, "--run-id", "EPR-earlier")...)
	if refused.err == nil || !strings.Contains(refused.stderr, "target changed") || startEventCount(t, f.workspace) != before {
		t.Fatalf("run-bound hand-off escaped to ordinary work: %#v", refused)
	}
	fields, _ := lifecycleResult(t, f.run(append(handoffArgs, "--run-id", "")...), "task.handoff")
	m := &epicPermitFixture{f: f, epic: epic, task: task}
	m.request.HandoffID, m.request.Head, m.request.Base = fields["handoff_id"].(string), head, fields["base"].(string)
	changes := changesInput("primary")
	event := lateReviewEvent(t, m, changes)
	if err := epicDryRun(t, m, event); err != nil {
		t.Fatalf("ordinary review before pre-approval: %v", err)
	}
	approveWithdrawalTestRun(t, f, epic)
	before = startEventCount(t, f.workspace)
	if err := epicDryRun(t, m, event); err == nil {
		t.Error("journal admitted ordinary review return for run work")
	}
	got := recordReviewTask(t, f, changes, "ordinary-changes", "agent:reviewer", task)
	if got.err == nil || startEventCount(t, f.workspace) != before {
		t.Fatalf("ordinary review returned run work: %#v", got)
	}
	path := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(path, []byte(mergeAdmissionJSON(t, reviewInput())), 0o600); err != nil {
		t.Fatal(err)
	}
	got = f.run("--json", "review", "record", task, "--input", path, "--actor", "agent:reviewer", "--idempotency-key", "ordinary-review", "--handoff", m.request.HandoffID)
	if got.err == nil || startEventCount(t, f.workspace) != before {
		t.Fatalf("loop recorded review of ordinary hand-off for run: %#v", got)
	}
	const link = "https://github.com/example/practice/actions/runs/123/job/456"
	handoff := commandResultFields(t, f, "show", task)["handoff"].(map[string]any)
	failure := mergerecord.CIFailure{HandoffID: m.request.HandoffID, Head: head, Check: "quality", RunID: 123, Attempt: 1, URL: link}
	if err := dryRunEpicCIReturn(t, m, failure); err == nil {
		t.Error("journal admitted ordinary CI return for run work")
	}
	assertCIReturnRefused(t, f, ciFailureArgs(task, handoff, "agent:loop", "quality", "1", link), "transition-not-permitted", "target")
	if state, _ := taskState(t, f, task); state != "in_review" {
		t.Fatalf("refusal changed task to %s", state)
	}
}

func TestPreApprovalRehearsalCIReturnAllowsStaleOrdinaryJudgeHold(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixtureWithTask(t, "sequential", `[".fid.toml"]`, "", "human:mark", "standard")
	configureEpicTargetMerge(t, f)
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "work.go")
	pr := "https://github.com/example/practice/pull/63"
	old, _ := lifecycleResult(t, f.run("--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "ordinary", "--pr", pr), "task.handoff")
	lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "agent:reviewer", task), "review.record")
	judge := judgeInput("HOLD")
	delete(judge, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, f, judge, "ordinary-judge", "agent:sol-judge", task), "review.record")
	// Ordinary work has a shadow judge. A subsequent review can return it.
	lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "ordinary-changes", "agent:reviewer", task), "review.record")
	run := approveWithdrawalTestRun(t, f, epic)
	hold = claimReportTask(t, f, epic, task)
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: pr, State: "OPEN", HeadSHA: head, BaseSHA: old["base"].(string), BaseRef: "epic/" + epic}}
	newHand, _ := lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "run-handoff", "--pr", pr, "--run-id", run["id"].(string)), "task.handoff")
	if newHand["handoff_id"] == old["handoff_id"] {
		t.Fatal("fixture reused old hand-off")
	}
	handoff := commandResultFields(t, f, "show", task)["handoff"].(map[string]any)
	const link = "https://github.com/example/practice/actions/runs/123/job/456"
	got, _ := lifecycleResult(t, f.run(ciFailureArgs(task, handoff, "agent:loop", "quality", "1", link)...), "rework.ci-failure")
	if got["returned"] != true {
		t.Fatalf("stale ordinary judge blocked the run's CI return: %v", got)
	}
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	if state, _ := taskState(t, f, task); state != "in_progress" {
		t.Fatalf("valid return left task %s", state)
	}
}

func TestPreApprovalRehearsalEpicMergeRejectsPreviousRunHandOff(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	permit := m.permit(t)
	at := m.f.clock().UTC().Truncate(time.Second)
	attempt := epicmerge.Attempt{ID: "EMA-dry-run", Attribution: epicmerge.Attribution, Method: "merge", At: at.Format(time.RFC3339), Permit: permit}
	dryRun := func() error {
		t.Helper()
		effect, err := journal.EpicMergeAttemptEffect(attempt)
		if err != nil {
			t.Fatal(err)
		}
		event := mergeAdmissionEvent(at, journal.EpicMergeAttemptFamily, journal.EpicMergeAttemptFamily, "epic-merge-attempt", attempt.ID, effect.Table, effect.Values)
		return epicDryRun(t, m, event)
	}
	if err := dryRun(); err != nil {
		t.Fatalf("current intent should be admissible: %v", err)
	}
	withdrawTestRun(t, m.f, m.epic)
	m.refuseInitial(t, "withdrawn")
	if err := dryRun(); err == nil {
		t.Error("journal admitted intent after withdrawal")
	}
	second := approveWithdrawalTestRun(t, m.f, m.epic)
	m.refuseInitial(t, "current epic run and target")
	m.request.Target.RunID = second["id"].(string)
	// The new run has the same epic branch and starting commit. The old
	// hand-off's own target must still prevent a new permission.
	m.refuseInitial(t, "latest hand-off")
	attempt.Permit.Request.Target.RunID = m.request.Target.RunID
	attempt.Permit.ApprovalID = m.request.Target.RunID
	if err := dryRun(); err == nil || !strings.Contains(err.Error(), "latest hand-off") {
		t.Fatalf("journal admitted intent using previous run's hand-off: %v", err)
	}
}
