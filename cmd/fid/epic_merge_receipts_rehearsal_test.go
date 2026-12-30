//go:build fid_epic_rehearsal

package main

import (
	"context"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/mergework"
)

const practiceMergedCommit = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func (m *epicPermitFixture) mergedResponse() {
	pr := m.remote["pr"].(map[string]any)
	pr["state"] = "MERGED"
	pr["mergedAt"] = "2026-12-25T10:11:00Z"
	pr["mergeCommit"] = map[string]any{"oid": practiceMergedCommit}
	m.remote["git/commits/"+practiceMergedCommit] = map[string]any{"sha": practiceMergedCommit, "tree": m.tree, "parents": []string{m.request.Base, m.request.Head}}
	m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, practiceMergedCommit)
}

func TestPreApprovalRehearsalEpicTaskMergeReceipts(t *testing.T) {
	t.Parallel()
	var next, outside string
	m := newEpicPermitFixtureWithSetup(t, "assured", "work.go", true, true, true, nil, func(f *statusFixture, epic, task string) {
		created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "Next work", "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "next"), "issue.create")
		next = created["issue"].(map[string]any)["id"].(string)
		outside = f.createTask("Outside work")
		linkPlanBlocker(t, f, task, next)
		linkPlanBlocker(t, f, task, outside)
	})
	ctx := context.Background()
	permit := m.permit(t)
	before := startEventCount(t, m.f.workspace)
	if refused := m.f.run("--json", "issue", "transition", m.task, "--to", "in_epic", "--actor", "agent:builder", "--idempotency-key", "forged-state"); refused.err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("generic transition entered in_epic: %#v", refused)
	}
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	if attempt.Attribution != epicmerge.Attribution || attempt.Method != "merge" || attempt.Permit.ApprovalID != permit.ApprovalID || attempt.Permit.Actor != "agent:loop" || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("attempt not durably attributed: %+v", attempt)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
	if _, err := mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t)); err == nil {
		t.Fatal("second merge send permitted")
	}
	if _, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t)); err == nil {
		t.Fatal("unmerged PR counted")
	}
	if startEventCount(t, m.f.workspace) != before+1 {
		t.Fatal("unmerged PR changed ledger")
	}
	m.mergedResponse()
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic || observed.Commit.SHA != practiceMergedCommit || observed.Commit.Tree != m.tree || !reflect.DeepEqual(observed.Commit.Parents, []string{m.request.Base, m.request.Head}) {
		t.Fatalf("merge observation = %+v, %v", observed, err)
	}
	if startEventCount(t, m.f.workspace) != before+2 {
		t.Fatal("merge observation not separately recorded")
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
	retry, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !reflect.DeepEqual(retry, observed) || startEventCount(t, m.f.workspace) != before+2 {
		t.Fatalf("observation retry = %+v, %v", retry, err)
	}
	assertEpicMergeQueue(t, m, next, outside)
	assertEpicMergeRecovery(t, m)
}

func assertEpicTaskState(t *testing.T, root, task, state string) {
	t.Helper()
	shown, _ := lifecycleResult(t, executeCommandForTest(root, "--json", "show", task), "issue.show")
	issue := shown["issue"].(map[string]any)
	if issue["status"] != state || issue["status_category"] != "started" || shown["completion"] != nil || shown["approval"].(map[string]any)["state"] != "missing" {
		t.Fatalf("unexpected state: %v", shown)
	}
	if state == "in_epic" {
		if shown["working"] != nil || shown["kept"] != nil {
			t.Fatalf("merged task still reserved: %v", shown)
		}
		receipt, ok := shown["epic_merge"].(map[string]any)
		if !ok || receipt["observation"].(map[string]any)["in_epic"] != true || receipt["attempt"].(map[string]any)["attribution"] != "epic-pre-approval" {
			t.Fatalf("missing epic receipt: %v", shown)
		}
		checks := shown["checks"].([]any)
		if len(checks) != 1 || checks[0].(map[string]any)["name"] != "unit" || checks[0].(map[string]any)["satisfied"] != true {
			t.Fatalf("show lost the recorded counting checks: %v", checks)
		}
		text := executeCommandForTest(root, "show", task)
		if text.err != nil || !strings.Contains(text.stdout, "in the epic") {
			t.Fatalf("show state: %#v", text)
		}
	}
}

func assertEpicMergeQueue(t *testing.T, m *epicPermitFixture, next, outside string) {
	t.Helper()
	result, _ := lifecycleResult(t, m.f.run("--json", "next", "--epic", m.epic), "next.get")
	if result["task"] == nil || result["task"].(map[string]any)["id"] != next {
		t.Fatalf("next task in epic not ready: %v", result)
	}
	foundOutside := false
	for _, raw := range result["queue"].([]any) {
		row := raw.(map[string]any)
		if row["id"] == outside {
			foundOutside = true
			if !reflect.DeepEqual(row["blocked_by"], []any{m.task}) {
				t.Fatalf("outside dependency lost: %v", row)
			}
		}
	}
	if !foundOutside {
		t.Fatal("outside dependent disappeared from queue")
	}
	unscoped, _ := lifecycleResult(t, m.f.run("--json", "next"), "next.get")
	for _, raw := range unscoped["queue"].([]any) {
		row := raw.(map[string]any)
		if row["id"] == outside && row["reason"] != "blocked" {
			t.Fatalf("outside dependent ready: %v", row)
		}
	}

	epicView, _ := lifecycleResult(t, m.f.run("--json", "show", m.epic), "issue.show")
	if epicView["progress"].(map[string]any)["done"] != float64(0) {
		t.Fatalf("epic merge counted as done: %v", epicView)
	}
	children := epicView["children"].([]any)
	if len(children) != 2 || children[0].(map[string]any)["status"] != "in_epic" || len(children[1].(map[string]any)["blocked_by"].([]any)) != 0 {
		t.Fatalf("epic show disagrees with scheduler: %v", children)
	}
	board, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	started := board["in_progress"].(map[string]any)["epics"].([]any)
	var found bool
	for _, epic := range started {
		for _, raw := range epic.(map[string]any)["tasks"].([]any) {
			row := raw.(map[string]any)
			if row["id"] == m.task {
				found = true
				if row["status"] != "in_epic" || row["status_category"] != "started" || row["working"] != nil || row["kept"] != nil || row["epic_merge"].(map[string]any)["observation"].(map[string]any)["in_epic"] != true {
					t.Fatalf("status disagrees with counted observation: %v", row)
				}
			}
		}
	}
	if !found {
		t.Fatal("status lost in-epic task")
	}
	status := m.f.run("status")
	if status.err != nil || !strings.Contains(status.stdout, "in the epic") {
		t.Fatalf("status state: %#v", status)
	}
	if closed := m.f.run("--json", "done", m.epic, "--actor", "human:mark", "--reason", "try close"); closed.err == nil {
		t.Fatalf("epic closed early: %#v", closed)
	}
	hold := claimReportTask(t, m.f, m.epic, next)
	lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start-next"), "task.start")
}

func assertEpicMergeRecovery(t *testing.T, m *epicPermitFixture) {
	t.Helper()
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
	original, _ := lifecycleResult(t, m.f.run("--json", "show", m.task), "issue.show")
	archive := filepath.Join(t.TempDir(), "merges.zip")
	lifecycleResult(t, m.f.run("--json", "export", "create", archive), "export.create")
	imported := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported, "--json", "export", "import", archive, "--repository", imported, "--idempotency-key", "epic-merge-import"), "export.import")
	backup := newBackupFixture(t)
	backup.setTarget(backup.target)
	decodeBackupSuccess(t, backup.backup(m.f.workspace, "--json"))
	project, err := config.ReadProjectIdentity(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	restored := backup.restoreWorkspace(project)
	decodeRestoreSuccess(t, backup.restore(restored, "--json"))
	for _, root := range []string{imported, restored} {
		assertEpicTaskState(t, root, m.task, "in_epic")
		shown, _ := lifecycleResult(t, executeCommandForTest(root, "--json", "show", m.task), "issue.show")
		if !reflect.DeepEqual(shown["epic_merge"], original["epic_merge"]) {
			t.Fatal("portable recovery changed the merge receipt")
		}
	}
}

func TestPreApprovalRehearsalEpicTaskMergeMismatch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*epicPermitFixture)
	}{
		{"wrong first parent", func(m *epicPermitFixture) {
			m.remote["git/commits/"+practiceMergedCommit].(map[string]any)["parents"] = []string{m.request.Head, m.request.Head}
		}},
		{"wrong second parent", func(m *epicPermitFixture) {
			m.remote["git/commits/"+practiceMergedCommit].(map[string]any)["parents"] = []string{m.request.Base, m.request.Base}
		}},
		{"squashed", func(m *epicPermitFixture) {
			m.remote["git/commits/"+practiceMergedCommit].(map[string]any)["parents"] = []string{m.request.Base}
		}},
		{"wrong tree", func(m *epicPermitFixture) {
			m.remote["git/commits/"+practiceMergedCommit].(map[string]any)["tree"] = m.request.Head
		}},
		{"wrong head", func(m *epicPermitFixture) { m.remote["pr"].(map[string]any)["headRefOid"] = m.request.Base }},
		{"advanced tip", func(m *epicPermitFixture) {
			m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, m.request.Head)
		}},
		{"retargeted", func(m *epicPermitFixture) { m.remote["pr"].(map[string]any)["baseRefName"] = "trunk" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			attempt, err := mergework.RecordEpicMergeAttempt(context.Background(), m.options, m.permit(t), m.runner(t))
			if err != nil {
				t.Fatal(err)
			}
			before := startEventCount(t, m.f.workspace)
			m.mergedResponse()
			tc.change(m)
			observed, err := mergework.ObserveEpicMerge(context.Background(), m.options, attempt.ID, m.runner(t))
			if err == nil || observed.InEpic || observed.ID == "" || startEventCount(t, m.f.workspace) != before+1 {
				t.Fatalf("mismatching merge must record a refusal: %+v, %v", observed, err)
			}
			assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
			shown, _ := lifecycleResult(t, m.f.run("--json", "show", m.task), "issue.show")
			receipt := shown["epic_merge"].(map[string]any)
			if shown["kept"] == nil || receipt["observation"].(map[string]any)["in_epic"] != false {
				t.Fatalf("mismatch released work or counted: %v", shown)
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild mismatch: %#v", rebuilt)
			}
			assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
		})
	}
}

func TestPreApprovalRehearsalEpicTaskMergeAfterWithdrawal(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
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
	m.mergedResponse()
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic {
		t.Fatalf("withdrawal lost already sent merge: %+v, %v", observed, err)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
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
	other, _ := lifecycleResult(t, m.f.run("--json", "issue", "create", "--kind", "epic", "--title", "Other epic", "--scheduling", "prioritised", "--actor", "human:mark", "--idempotency-key", "other-epic"), "issue.create")
	otherID := other["issue"].(map[string]any)["id"].(string)
	if moved := m.f.run("--json", "issue", "move", m.task, "--epic", otherID, "--actor", "human:mark", "--reason", "Try moving merged work", "--idempotency-key", "move-merged"); moved.err == nil || !strings.Contains(moved.stderr, "merged into an epic cannot move") {
		t.Fatalf("merged task moved: %#v", moved)
	}
}

func TestPreApprovalRehearsalEpicTaskMergeAttemptRechecksPermission(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	ctx := context.Background()
	permit := m.permit(t)
	before := startEventCount(t, m.f.workspace)
	m.remote["pr"].(map[string]any)["headRefOid"] = m.request.Base
	if _, err := mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t)); err == nil || !strings.Contains(err.Error(), "head or base") || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("stale PR allowed merge attempt: %v", err)
	}
	m.remote = m.greenResponses(t)
	lifecycleResult(t, m.f.run("--json", "epic", "withdraw", m.epic, "--actor", "human:mark", "--reason", "Stop before send"), "epic.withdraw")
	before = startEventCount(t, m.f.workspace)
	if _, err := mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t)); err == nil || !strings.Contains(err.Error(), "withdrawn") || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("withdrawn approval allowed merge attempt: %v", err)
	}
}

func TestPreApprovalRehearsalEpicTaskMergeConcurrentAttempt(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	permit := m.permit(t)
	before := startEventCount(t, m.f.workspace)
	type result struct {
		attempt epicmerge.Attempt
		err     error
	}
	results := make(chan result, 2)
	runner := m.runner(t)
	for range 2 {
		go func() {
			var r result
			defer func() { results <- r }()
			r.attempt, r.err = mergework.RecordEpicMergeAttempt(context.Background(), m.options, permit, runner)
		}()
	}
	successes := 0
	for range 2 {
		r := <-results
		if r.err == nil && r.attempt.ID != "" {
			successes++
		}
	}
	if successes != 1 || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("concurrent attempt: %d new permits, want one", successes)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
}

func TestPreApprovalRehearsalEpicTaskMergeClosedUnmerged(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	before := startEventCount(t, m.f.workspace)
	m.remote["pr"].(map[string]any)["state"] = "CLOSED"
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err == nil || observed.ID == "" || observed.InEpic || observed.Commit.SHA != "" || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("closed PR must have a durable unmerged outcome: %+v, %v", observed, err)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
	retry, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err == nil || !reflect.DeepEqual(retry, observed) || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("closed PR observation retry = %+v, %v", retry, err)
	}
	withdrawn, _ := lifecycleResult(t, m.f.run("--json", "epic", "withdraw", m.epic, "--actor", "human:mark", "--reason", "Stop after closed PR"), "epic.withdraw")
	receipts := withdrawn["merge_attempts"].([]any)
	if len(receipts) != 1 || receipts[0].(map[string]any)["observation"].(map[string]any)["state"] != "CLOSED" {
		t.Fatalf("withdrawal lost closure observation: %v", withdrawn)
	}
}
