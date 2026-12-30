//go:build fid_epic_rehearsal

package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalEpicTaskMergeAfterWithdrawal(t *testing.T) {
	t.Parallel()
	var next string
	m := newEpicPermitFixtureWithSetup(t, "agent:planner", "assured", "work.go", true, true, true, nil, func(f *statusFixture, epic, task string) {
		created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "Unstarted work", "--lane", "assured", "--actor", "agent:planner", "--idempotency-key", "unstarted"), "issue.create")
		next = created["issue"].(map[string]any)["id"].(string)
		linkPlanBlocker(t, f, task, next)
	})
	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, _ := lifecycleResult(t, m.f.run("--json", "epic", "withdraw", m.epic, "--actor", "human:mark", "--reason", "Stop during send"), "epic.withdraw")
	receipts := withdrawn["merge_attempts"].([]any)
	if len(receipts) != 1 || receipts[0].(map[string]any)["attempt"].(map[string]any)["id"] != attempt.ID || receipts[0].(map[string]any)["observation"] != nil {
		t.Fatalf("withdrawal did not report pending attempt: %v", withdrawn)
	}
	assertMergeRestartRefused(t, m, attempt.ID)
	m.mergedResponse(attempt)
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic {
		t.Fatalf("withdrawal lost already sent merge: %+v, %v", observed, err)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
	assertWithdrawnMergeAcceptance(t, m, next)
	assertMergeRestartRefused(t, m, attempt.ID)
	if text := m.f.run("show", next); text.err != nil || !strings.Contains(text.stdout, "Blocked by") || !strings.Contains(text.stdout, m.task) {
		t.Fatalf("withdrawal lost the dependent task's blocker: %#v", text)
	}
	closed := m.f.run("--json", "done", m.epic, "--actor", "human:mark", "--reason", "Close before landing")
	if closed.err == nil || !strings.Contains(closed.stderr, m.task) {
		t.Fatalf("epic must wait for its in-epic task: %#v", closed)
	}
	assertJSONFailureCode(t, closed.stderr, "task.done", "done-epic-open-tasks")
	if outcome := m.f.run("--json", "done", m.task, "--actor", "agent:loop"); outcome.err == nil {
		t.Fatalf("ordinary done counted in-epic task: %#v", outcome)
	}
	if outcome := m.f.run("--json", "takeover", m.task, "--actor", "human:mark", "--reason", "Try to re-hold merged work", "--idempotency-key", "take-merged"); outcome.err == nil || !strings.Contains(outcome.stderr, "merged into its epic") {
		t.Fatalf("merged task claimed: %#v", outcome)
	}
	if outcome := m.f.run("--json", "issue", "transition", m.task, "--to", "cancelled", "--actor", "human:mark", "--reason", "Try to cancel merged work", "--idempotency-key", "cancel-merged"); outcome.err == nil || !strings.Contains(outcome.stderr, "in-epic") {
		t.Fatalf("merged task cancelled: %#v", outcome)
	}
	other, _ := lifecycleResult(t, m.f.run("--json", "issue", "create", "--kind", "epic", "--title", "Other epic", "--scheduling", "sequential", "--actor", "human:mark", "--idempotency-key", "other-epic"), "issue.create")
	otherID := other["issue"].(map[string]any)["id"].(string)
	if moved := m.f.run("--json", "issue", "move", m.task, "--epic", otherID, "--actor", "human:mark", "--reason", "Try moving merged work", "--idempotency-key", "move-merged"); moved.err == nil || !strings.Contains(moved.stderr, "merged into an epic cannot move") {
		t.Fatalf("merged task moved: %#v", moved)
	}
	assertOtherRunDependency(t, m, otherID)
}

func TestPreApprovalRehearsalEpicTaskMergeWithdrawalPrompts(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"MERGED", "CLOSED"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			var sibling string
			m := newEpicPermitFixtureWithSetup(t, "agent:planner", "assured", "work.go", true, true, true, nil, func(f *statusFixture, epic, _ string) {
				created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "Unstarted sibling", "--lane", "assured", "--actor", "agent:planner", "--idempotency-key", "sibling"), "issue.create")
				sibling = created["issue"].(map[string]any)["id"].(string)
			})
			ctx := context.Background()
			attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
			if err != nil {
				t.Fatal(err)
			}
			lifecycleResult(t, m.f.run("--json", "epic", "withdraw", m.epic, "--actor", "human:mark", "--reason", "Stop during send"), "epic.withdraw")
			assertWithdrawnPendingPrompt(t, m, sibling, attempt.ID)
			if state == "MERGED" {
				m.mergedResponse(attempt)
				m.remote["pr"].(map[string]any)["baseRefName"] = "trunk"
			} else {
				m.remote["pr"].(map[string]any)["state"] = "CLOSED"
			}
			observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
			if err == nil || observed.ID == "" || observed.InEpic || observed.State != state {
				t.Fatalf("expected uncounted merge outcome: %+v, %v", observed, err)
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			if state == "CLOSED" {
				assertWithdrawnPendingPrompt(t, m, sibling, "")
			} else {
				assertWithdrawnPendingPrompt(t, m, sibling, attempt.ID)
			}
		})
	}
}

func assertWithdrawnPendingPrompt(t *testing.T, m *epicPermitFixture, sibling, attempt string) {
	t.Helper()
	board, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	prompts := map[string]map[string]any{}
	for _, raw := range board["needs_you"].([]any) {
		item := raw.(map[string]any)
		if item["kind"] == "accept" {
			prompts[item["subject"].(map[string]any)["id"].(string)] = item
		}
	}
	human := m.f.run("status")
	output := strings.Join(strings.Fields(human.stdout), " ")
	if human.err != nil {
		t.Fatalf("status text: %#v", human)
	}
	for _, id := range []string{m.task, sibling} {
		prompt := prompts[id]
		action, _ := prompt["next_action"].(string)
		cancel := "fid issue transition " + id + " --to cancelled"
		wantCancel := id == sibling || attempt == ""
		if !strings.Contains(action, "fid accept "+id) || strings.Contains(action, cancel) != wantCancel || strings.Contains(output, cancel) != wantCancel {
			t.Errorf("status offered incorrect acceptance or cancellation for %s: %v\n%s", id, prompt, output)
		}
	}
	if attempt != "" {
		summary, _ := prompts[m.task]["summary"].(string)
		if !strings.Contains(summary, attempt) || !strings.Contains(output, attempt) || !strings.Contains(summary, "reconcile") {
			t.Errorf("status did not explain the pending reconciliation: %v\n%s", prompts[m.task], output)
		}
	}
}

func assertMergeRestartRefused(t *testing.T, m *epicPermitFixture, attempt string) {
	t.Helper()
	before := startEventCount(t, m.f.workspace)
	conn, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	prior, err := epicrun.Latest(conn, m.epic)
	if err != nil || prior == nil {
		t.Fatalf("read withdrawn run: %v", err)
	}
	at := m.f.clock().UTC().Truncate(time.Second)
	prior.ID, prior.At = "EPR-dry-run", at.Format(time.RFC3339)
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "epic.pre-approve", CommandName: "epic.pre-approve", OccurredAt: at,
		ActorV2:   journal.EventActor{ActorType: "human", ActorID: "mark", Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"},
		Aggregate: journal.Aggregate{Type: "epic", ID: m.epic, Sequence: 1},
		Effects:   []journal.Effect{{Op: "insert", Table: "epic_runs", PK: map[string]any{"id": prior.ID}, Values: map[string]any{"epic_id": m.epic, "record_json": mergeAdmissionJSON(t, prior)}}}}
	if err := journal.DryRunProjectEvent(conn, event); err == nil || !strings.Contains(err.Error(), attempt) || !strings.Contains(err.Error(), "reconcile") {
		t.Errorf("journal admitted a new run with a prior unreconciled attempt: %v", err)
	}
	refused := runPreApproval(m.f, preApprovalRunner(t, m.f, "success"), "human:mark", m.epic, m.epic+"\n", true, true)
	if refused.err == nil || !strings.Contains(refused.stderr, attempt) || !strings.Contains(refused.stderr, "reconcile") || strings.Contains(refused.stderr, "Type "+m.epic+" to pre-approve") || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("new pre-approval did not require reconciliation of prior run: %#v", refused)
	}
}

func assertWithdrawnMergeAcceptance(t *testing.T, m *epicPermitFixture, next string) {
	t.Helper()
	board, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	var unstartedPrompt bool
	for _, raw := range board["needs_you"].([]any) {
		item := raw.(map[string]any)
		if item["kind"] != "accept" {
			continue
		}
		id := item["subject"].(map[string]any)["id"]
		if id == m.task {
			t.Errorf("withdrawn merged work prompted for individual acceptance or cancellation: %v", item)
		}
		unstartedPrompt = unstartedPrompt || id == next
	}
	if !unstartedPrompt {
		t.Error("status hid the unstarted agent-created task's acceptance prompt")
	}
}

// A different epic can start a new run after withdrawal, but any dependency
// on work merged during the withdrawn run remains outstanding.
func assertOtherRunDependency(t *testing.T, m *epicPermitFixture, other string) {
	t.Helper()
	created, _ := lifecycleResult(t, m.f.run("--json", "issue", "create", "--kind", "task", "--epic", other, "--sequence", "1", "--title", "Outside run", "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "outside-run"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	linkPlanBlocker(t, m.f, m.task, task)
	lifecycleResult(t, m.f.run("--json", "epic", "validation", "add", other, "--claim", "Other work", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "other-validation"), "epic.validation.add")
	approved := runPreApproval(m.f, preApprovalRunner(t, m.f, "success"), "human:mark", other, other+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("another epic could not pre-approve: %#v", approved)
	}
	assertOutsideMergeDependency(t, m, task)
	text := m.f.run("show", task)
	if text.err != nil || !strings.Contains(text.stdout, "Blocked by") || !strings.Contains(text.stdout, m.task) {
		t.Fatalf("other current run lost its external blocker: %#v", text)
	}
}

func TestPreApprovalRehearsalEpicTaskMergeMovedPending(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	lifecycleResult(t, m.f.run("--json", "epic", "withdraw", m.epic, "--actor", "human:mark", "--reason", "Stop during send"), "epic.withdraw")
	other, _ := lifecycleResult(t, m.f.run("--json", "issue", "create", "--kind", "epic", "--title", "Other epic", "--scheduling", "sequential", "--actor", "human:mark", "--idempotency-key", "other-epic"), "issue.create")
	id := other["issue"].(map[string]any)["id"].(string)
	lifecycleResult(t, m.f.run("--json", "epic", "validation", "add", id, "--claim", "Other work", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "other-validation"), "epic.validation.add")
	lifecycleResult(t, m.f.run("--json", "issue", "move", m.task, "--epic", id, "--actor", "human:mark", "--reason", "Move before merge observed", "--idempotency-key", "move-pending"), "issue.move")

	refuseNewRun := func() {
		t.Helper()
		for _, epic := range []string{m.epic, id} {
			before := startEventCount(t, m.f.workspace)
			refused := runPreApproval(m.f, preApprovalRunner(t, m.f, "success"), "human:mark", epic, epic+"\n", true, true)
			if refused.err == nil || !strings.Contains(refused.stderr, attempt.ID) || !strings.Contains(refused.stderr, "reconcile") || startEventCount(t, m.f.workspace) != before {
				t.Fatalf("moved task escaped prior merge attempt for %s: %#v", epic, refused)
			}
		}
	}
	refuseNewRun()
	m.mergedResponse(attempt)
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err == nil || observed.ID == "" || observed.InEpic {
		t.Fatalf("moved task counted in its new epic: %+v, %v", observed, err)
	}
	refuseNewRun()
}

func TestPreApprovalRehearsalEpicTaskMergeMovedIntoOpenRun(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"MERGED", "CLOSED"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			ctx := context.Background()
			attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
			if err != nil {
				t.Fatal(err)
			}
			lifecycleResult(t, m.f.run("--json", "epic", "withdraw", m.epic, "--actor", "human:mark", "--reason", "Stop during send"), "epic.withdraw")
			other, _ := lifecycleResult(t, m.f.run("--json", "issue", "create", "--kind", "epic", "--title", "Destination epic", "--scheduling", "sequential", "--actor", "human:mark", "--idempotency-key", "destination"), "issue.create")
			id := other["issue"].(map[string]any)["id"].(string)
			lifecycleResult(t, m.f.run("--json", "issue", "create", "--kind", "task", "--epic", id, "--sequence", "2", "--title", "Other work", "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "other-work"), "issue.create")
			lifecycleResult(t, m.f.run("--json", "epic", "validation", "add", id, "--claim", "Other work", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "other-validation"), "epic.validation.add")
			runner := preApprovalRunner(t, m.f, "success")
			approved := runPreApproval(m.f, runner, "human:mark", id, id+"\n", true, true)
			if approved.err != nil {
				t.Fatalf("destination pre-approval: %#v", approved)
			}
			runID := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)["id"].(string)
			lifecycleResult(t, m.f.run("--json", "issue", "move", m.task, "--epic", id, "--sequence", "1", "--actor", "human:mark", "--reason", "Move during earlier merge", "--idempotency-key", "move-into-open"), "issue.move")
			assertPreApprovalPermission(t, m.f, id, runID, "paused")
			assertMovedMergeReapprovalRefused(t, m, id, attempt.ID)

			if state == "MERGED" {
				m.mergedResponse(attempt)
			} else {
				m.remote["pr"].(map[string]any)["state"] = "CLOSED"
			}
			observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
			if err == nil || observed.ID == "" || observed.InEpic || observed.State != state {
				t.Fatalf("moved task outcome: %+v, %v", observed, err)
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			if state == "MERGED" {
				assertMovedMergeReapprovalRefused(t, m, id, attempt.ID)
				assertPreApprovalPermission(t, m.f, id, runID, "paused")
				return
			}
			if err := dryRunMovedMergeReapproval(t, m, id); err != nil {
				t.Fatalf("closed unmerged attempt blocked re-approval in journal: %v", err)
			}
			confirmed := runPreApproval(m.f, runner, "human:mark", id, "yes current\n"+id+"\n", true, true)
			if confirmed.err != nil {
				t.Fatalf("closed unmerged attempt blocked re-approval: %#v", confirmed)
			}
			assertPreApprovalPermission(t, m.f, id, runID, "current")
		})
	}
}

func assertMovedMergeReapprovalRefused(t *testing.T, m *epicPermitFixture, epic, attempt string) {
	t.Helper()
	before := startEventCount(t, m.f.workspace)
	if err := dryRunMovedMergeReapproval(t, m, epic); err == nil || !strings.Contains(err.Error(), attempt) || !strings.Contains(err.Error(), "reconcile") {
		t.Errorf("journal admitted foreign unreconciled merge into run: %v", err)
	}
	refused := runPreApproval(m.f, preApprovalRunner(t, m.f, "success"), "human:mark", epic, "yes current\n"+epic+"\n", true, true)
	if refused.err == nil || !strings.Contains(refused.stderr, attempt) || !strings.Contains(refused.stderr, "reconcile") || strings.Contains(refused.stderr, "still counts and brief version") || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("re-approval did not refuse foreign unreconciled attempt before preview: %#v", refused)
	}
	assertReapprovalStatus(t, m.f, epic, "reconcile prior epic merge attempt "+attempt, "fid epic pre-approve "+epic)
}

func dryRunMovedMergeReapproval(t *testing.T, m *epicPermitFixture, epic string) error {
	t.Helper()
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	run, err := epicrun.Latest(q, epic)
	if err != nil || run == nil {
		t.Fatalf("read destination run: %v", err)
	}
	binding, err := epicplan.RunBindingAt(q, epic, m.f.workspace, run.Base.Commit)
	if err != nil {
		t.Fatal(err)
	}
	const approvalID = "ERA-dry-run"
	a := epicrun.Reapproval{ID: approvalID, RunID: run.ID, EpicID: epic, PreviousApprovalID: run.ID, Source: run.Base,
		Plan: binding, Cancelled: []string{}, ProtectedPaths: run.ProtectedPaths, CI: run.CI, InstallIndependent: true,
		Actor: "human:mark", Reason: "Confirm moved task", At: m.f.clock().UTC().Truncate(time.Second).Format(time.RFC3339),
		Confirmations: []epicrun.TaskConfirmation{{TaskID: m.task, Counts: true, BriefVersion: "current", Brief: epicplan.ApprovedBrief{ApprovalID: approvalID}}}}
	return dryRunReapproval(t, q, m.f, a)
}
