//go:build fid_epic_rehearsal

package main

import (
	"context"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/mergework"
)

const practiceMergedCommit = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func (m *epicPermitFixture) mergedResponse(attempt epicmerge.Attempt) {
	pr := m.remote["pr"].(map[string]any)
	pr["state"] = "MERGED"
	pr["mergedAt"] = attempt.At // GitHub and fid record time to the second.
	pr["mergeCommit"] = map[string]any{"oid": practiceMergedCommit}
	m.remote["git/commits/"+practiceMergedCommit] = map[string]any{"sha": practiceMergedCommit, "tree": m.tree, "parents": []string{m.request.Base, m.request.Head}}
	m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, practiceMergedCommit)
}

func TestPreApprovalRehearsalEpicTaskMergeReceipts(t *testing.T) {
	t.Parallel()
	var next, outside string
	m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, func(f *statusFixture, epic, task string) {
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
	nextText := m.f.run("next", "--epic", m.epic, "--explain")
	message := strings.Join(strings.Fields(nextText.stdout), " ")
	if nextText.err != nil || !strings.Contains(message, "Epic merge unavailable:") || !strings.Contains(message, attempt.ID) || strings.Contains(message, "Default update unavailable") {
		t.Errorf("pending merge diagnostic: %#v", nextText)
	}
	if _, err := mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t)); err == nil {
		t.Fatal("second merge send permitted")
	}
	if _, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t)); err == nil {
		t.Fatal("unmerged PR counted")
	}
	if startEventCount(t, m.f.workspace) != before+1 {
		t.Fatal("unmerged PR changed ledger")
	}
	m.mergedResponse(attempt)
	at, err := time.Parse(time.RFC3339, attempt.At)
	if err != nil {
		t.Fatal(err)
	}
	mergedAt := at.Add(time.Second)
	m.remote["pr"].(map[string]any)["mergedAt"] = mergedAt.Format(time.RFC3339)
	m.options.Clock = func() time.Time { return mergedAt.Add(time.Second) }
	m.f.clock = m.options.Clock
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic || observed.Commit.SHA != practiceMergedCommit || observed.Commit.Tree != m.tree || observed.MergedAt != mergedAt.Format(time.RFC3339) || !reflect.DeepEqual(observed.Commit.Parents, []string{m.request.Base, m.request.Head}) {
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
	addPlanCriterion(t, m.f, next, "Changed criterion pauses the run", 1)
	assertMergeDependencyViews(t, m, next, outside, "in_progress", false)
	// The same run may confirm work that already counted in that run.
	reapproved := runPreApproval(m.f, preApprovalRunner(t, m.f, "success"), "human:mark", m.epic, "yes current\nyes current\n"+m.epic+"\n", true, true)
	if reapproved.err != nil {
		t.Fatalf("re-approval refused same-run merged work: %#v", reapproved)
	}
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild after re-approval: %#v", rebuilt)
	}
	assertPreApprovalPermission(t, m.f, m.epic, m.request.Target.RunID, "current")
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
	assertMergeDependencyViews(t, m, next, outside, "in_progress", true)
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
	assertMergeDependencyViews(t, m, next, outside, "ready", true)
	hold := claimReportTask(t, m.f, m.epic, next)
	lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start-next"), "task.start")
	assertMergeDependencyViews(t, m, next, outside, "in_progress", true)
}

func assertMergeDependencyViews(t *testing.T, m *epicPermitFixture, next, outside, section string, satisfied bool) {
	t.Helper()
	for _, task := range []string{next, outside} {
		shown, _ := lifecycleResult(t, m.f.run("--json", "show", task), "issue.show")
		links := shown["blocked_by"].([]any)
		if len(links) != 1 || links[0].(map[string]any)["id"] != m.task {
			t.Errorf("show JSON lost the full dependency link for %s: %v", task, links)
		}
		human := m.f.run("show", task)
		if human.err != nil || strings.Contains(human.stdout, "Blocked by") != (task == outside || !satisfied) {
			t.Errorf("show text disagrees with current run's blockers for %s: %#v", task, human)
		}
	}
	board, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	for _, epic := range board[section].(map[string]any)["epics"].([]any) {
		for _, raw := range epic.(map[string]any)["tasks"].([]any) {
			row := raw.(map[string]any)
			if row["id"] == next {
				want := []any{}
				if !satisfied {
					want = append(want, m.task)
				}
				if !reflect.DeepEqual(row["blocked_by"], want) {
					t.Errorf("status %s disagrees with current run's blockers: %v", section, row)
				}
				return
			}
		}
	}
	t.Errorf("status %s lost dependent task %s", section, next)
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
		{"preceding merge", func(m *epicPermitFixture) {
			m.remote["pr"].(map[string]any)["mergedAt"] = "2000-01-01T00:00:00Z"
		}},
		{"cross repository", func(m *epicPermitFixture) { m.remote["pr"].(map[string]any)["isCrossRepository"] = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			attempt, err := mergework.RecordEpicMergeAttempt(context.Background(), m.options, m.permit(t), m.runner(t))
			if err != nil {
				t.Fatal(err)
			}
			before := startEventCount(t, m.f.workspace)
			original, _ := lifecycleResult(t, m.f.run("--json", "show", m.task), "issue.show")
			m.mergedResponse(attempt)
			tc.change(m)
			observed, err := mergework.ObserveEpicMerge(context.Background(), m.options, attempt.ID, m.runner(t))
			if err == nil || observed.InEpic || observed.ID == "" || startEventCount(t, m.f.workspace) != before+1 {
				t.Fatalf("mismatching merge must record a refusal: %+v, %v", observed, err)
			}
			pr := m.remote["pr"].(map[string]any)
			if observed.MergedAt != pr["mergedAt"] || observed.CrossRepository != pr["isCrossRepository"] {
				t.Fatalf("mismatch lost GitHub's reported time or repository scope: %+v", observed)
			}
			assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
			shown, _ := lifecycleResult(t, m.f.run("--json", "show", m.task), "issue.show")
			receipt := shown["epic_merge"].(map[string]any)
			saved := receipt["observation"].(map[string]any)
			if shown["kept"] == nil || !reflect.DeepEqual(shown["kept"], original["kept"]) || saved["in_epic"] != false || saved["id"] != observed.ID || saved["merged_at"] != pr["mergedAt"] || saved["cross_repository"] != pr["isCrossRepository"] {
				t.Fatalf("mismatch released work, counted or lost observed facts: %v", shown)
			}
			retry, err := mergework.ObserveEpicMerge(context.Background(), m.options, attempt.ID, m.runner(t))
			if err == nil || !reflect.DeepEqual(retry, observed) || startEventCount(t, m.f.workspace) != before+1 {
				t.Fatalf("mismatch retry changed the recorded outcome: %+v, %v", retry, err)
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild mismatch: %#v", rebuilt)
			}
			assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
			rebuilt, _ := lifecycleResult(t, m.f.run("--json", "show", m.task), "issue.show")
			if !reflect.DeepEqual(rebuilt["kept"], original["kept"]) || !reflect.DeepEqual(rebuilt["epic_merge"], receipt) {
				t.Fatalf("rebuild changed mismatched receipt or reservation: %v", rebuilt)
			}
		})
	}
}

func TestPreApprovalRehearsalEpicTaskMergeIdentity(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	before := startEventCount(t, m.f.workspace)
	original, _ := lifecycleResult(t, m.f.run("--json", "show", m.task), "issue.show")
	m.mergedResponse(attempt)
	// The lookup of the PR's reported commit returns another commit with
	// exactly the expected parents, tree and branch tip.
	const reported = "cccccccccccccccccccccccccccccccccccccccc"
	m.remote["pr"].(map[string]any)["mergeCommit"] = map[string]any{"oid": reported}
	m.remote["git/commits/"+reported] = m.remote["git/commits/"+practiceMergedCommit]
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err == nil || !strings.Contains(err.Error(), "invalid GitHub commit identity") || observed.ID != "" || observed.InEpic || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("wrong commit identity must leave attempt pending: %+v, %v", observed, err)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", m.task), "issue.show")
	if shown["kept"] == nil || !reflect.DeepEqual(shown["kept"], original["kept"]) || !reflect.DeepEqual(shown["epic_merge"], original["epic_merge"]) || shown["epic_merge"].(map[string]any)["observation"] != nil {
		t.Fatalf("identity refusal changed the reservation or pending receipt: %v", shown)
	}
	m.mergedResponse(attempt)
	observed, err = mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic || observed.AttemptID != attempt.ID || observed.Commit.SHA != practiceMergedCommit || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("consistent retry did not count the original attempt: %+v, %v", observed, err)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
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
	lifecycleResult(t, m.f.run("--json", "issue", "transition", m.task, "--to", "cancelled", "--actor", "human:mark", "--reason", "PR closed without merging"), "issue.transition")
	fresh := runPreApproval(m.f, preApprovalRunner(t, m.f, "success"), "human:mark", m.epic, m.epic+"\n", true, true)
	if fresh.err != nil {
		t.Fatalf("closed unmerged attempt blocked new pre-approval: %#v", fresh)
	}
}
