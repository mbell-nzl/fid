//go:build !fid_epic_rehearsal

package main

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"time"

	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalDisabledInNormalBuild(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	before := startEventCount(t, f.workspace)
	r := f.runWithEpicAnswer(epic+"\n", "--json", "epic", "pre-approve", epic, "--actor", "human:mark", "--reason", "Reviewed plan")
	if r.err == nil || !strings.Contains(r.stderr, "pre-approval is disabled") {
		t.Fatalf("pre-approve = %#v", r)
	}
	// Even with redirected input and output, the CLI must identify the
	// disabled feature, and direct domain callers have the same restriction.
	nonTerminal := f.run("--json", "epic", "pre-approve", epic, "--actor", "human:mark", "--reason", "Reviewed plan")
	if nonTerminal.err == nil || !strings.Contains(nonTerminal.stderr, "pre-approval is disabled") {
		t.Fatalf("disabled CLI with redirected streams: %#v", nonTerminal)
	}
	o := epicwork.PreApprovalOptions{Options: epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Reviewed plan"}}
	if _, err := epicwork.PreApprove(t.Context(), o); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled direct pre-approval: %v", err)
	}
	binding := epicreview.Binding{EpicID: epic, RunID: "EPR-historical", ApprovalID: "EPR-historical", Head: strings.Repeat("a", 40)}
	if _, err := epicwork.RecordLandingRollback(o.Options, binding, "Revert the merge"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled epic review recording: %v", err)
	}
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	if _, err := epicrun.RequireCurrent(q, f.workspace, epic, "EPR-missing"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled direct permission: %v", err)
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("disabled pre-approval wrote to the ledger")
	}
}

// A journal from a rehearsal build remains readable by an installed build.
// Construct the historical record through journal admission, then exercise the
// actual export/import and backup/restore paths with the normal build.
func TestPreApprovalDisabledAfterRecovery(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	const path = "docs/brief.md"
	originalCommit := commitPlanDocument(t, f, path, "Original brief\n")
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "brief"), "issue.update")
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	subtask := createAcceptanceTask(t, f, "agent:planner", "subtask", task)
	acceptDecision(t, f, subtask)
	var original epicrun.Record
	writeHistoricalBlockerEvent(t, f, "epic.pre-approve", "epic.pre-approve", "epic", epic, func(q *sql.DB, lock *journal.WriteLock, e journal.Event) error {
		loaded, err := policy.Load(f.workspace)
		if err != nil {
			return err
		}
		binding, err := epicplan.RunBindingAt(q, epic, f.workspace, loaded.Source.Commit)
		if err != nil {
			return err
		}
		original = epicrun.Record{Version: epicrun.RecordVersion, ID: "EPR-historical", EpicID: epic, Branch: "epic/" + epic, Base: loaded.Source, Repository: "example/practice", Plan: binding, Cancelled: []string{}, ProtectedPaths: loaded.Effective.EpicProtectedPaths, InstallIndependent: true, Actor: "human:mark", Reason: "Rehearsed plan", At: e.OccurredAt.Format(time.RFC3339), CI: []github.WorkflowRun{{ID: 1, Attempt: 1, WorkflowID: 1, Name: "CI", Path: ".github/workflows/ci.yml", Event: "push", HeadSHA: loaded.Source.Commit, HeadBranch: "trunk", Status: "completed", Conclusion: "success", URL: "https://github.com/example/practice/actions/runs/1"}}}
		raw, err := json.Marshal(original)
		if err != nil {
			return err
		}
		e.Effects = []journal.Effect{{Op: "insert", Table: "epic_runs", PK: map[string]any{"id": original.ID}, Values: map[string]any{"epic_id": epic, "record_json": string(raw)}}}
		_, err = journal.CommitEvent(lock, q, e)
		return err
	})
	const reviewID = "ELR-historical"
	binding := epicreview.Binding{EpicID: epic, RunID: original.ID, ApprovalID: original.ID, Head: original.Base.Commit}
	writeHistoricalBlockerEvent(t, f, journal.EpicLandingReviewFamily, journal.EpicLandingReviewFamily, "epic-landing-review", reviewID, func(q *sql.DB, lock *journal.WriteLock, e journal.Event) error {
		rollback := epicreview.Record{ID: reviewID, Kind: epicreview.Rollback, Binding: binding, Rollback: "Revert the epic merge.",
			RecordedBy: "human:mark", At: e.OccurredAt.Format(time.RFC3339)}
		effect, err := journal.EpicLandingReviewEffect(rollback)
		if err != nil {
			return err
		}
		e.Effects = []journal.Effect{effect}
		if err := journal.DryRunProjectEvent(q, e); err == nil || !strings.Contains(err.Error(), "earlier rehearsal build") {
			t.Fatalf("disabled build admitted a head-only landing review: %v", err)
		}
		return nil
	})
	newCommit := commitPlanDocument(t, f, path, "New brief\n")
	addPlanCriterion(t, f, subtask, "Changed requirement in disabled run", 1)
	var reapproved epicrun.Reapproval
	writeHistoricalBlockerEvent(t, f, "epic.reapprove", "epic.pre-approve", "epic", epic, func(q *sql.DB, lock *journal.WriteLock, e journal.Event) error {
		binding, err := epicplan.RunBindingAt(q, epic, f.workspace, newCommit)
		if err != nil {
			return err
		}
		ci := append([]github.WorkflowRun(nil), original.CI...)
		ci[0].HeadSHA = newCommit
		const id = "ERA-historical"
		doc := binding.Snapshot.Documents.Files[0]
		reapproved = epicrun.Reapproval{ID: id, RunID: original.ID, EpicID: epic, PreviousApprovalID: original.ID,
			Source: policy.Source{Ref: original.Base.Ref, Commit: newCommit}, Plan: binding, Cancelled: []string{},
			ProtectedPaths: original.ProtectedPaths, CI: ci, InstallIndependent: true, Actor: "human:mark", Reason: "Reviewed changed plan", At: e.OccurredAt.Format(time.RFC3339),
			Confirmations: []epicrun.TaskConfirmation{{TaskID: task, Counts: true, BriefVersion: "current",
				Brief: epicplan.ApprovedBrief{ApprovalID: id, Commit: newCommit, Path: path, Digest: doc.Digest}}}}
		raw, err := json.Marshal(reapproved)
		if err != nil {
			return err
		}
		e.Effects = []journal.Effect{{Op: "insert", Table: "epic_run_reapprovals", PK: map[string]any{"id": id}, Values: map[string]any{"epic_run_id": original.ID, "record_json": string(raw)}}}
		_, err = journal.CommitEvent(lock, q, e)
		return err
	})
	assertDisabled := func(root string) {
		t.Helper()
		shown, _ := lifecycleResult(t, executeCommandForTest(root, "--json", "show", epic), "issue.show")
		v := shown["pre_approval"].(map[string]any)
		if v["state"] != "disabled" || v["run"].(map[string]any)["id"] != original.ID {
			t.Fatalf("recovered pre-approval = %v", v)
		}
		q, err := reviewwork.OpenProjection(root)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = q.Close() }()
		got, err := epicrun.Latest(q, epic)
		if err != nil || got == nil || !reflect.DeepEqual(original, *got) {
			t.Fatalf("recovered run = %+v, %v; want %+v", got, err, original)
		}
		history, err := epicrun.ReadReapprovals(q, original.ID)
		if err != nil || len(history) != 1 || !reflect.DeepEqual(history[0], reapproved) {
			t.Fatalf("recovered approval history = %+v, %v; want %+v", history, err, reapproved)
		}
		reviews, err := epicwork.ReadLandingReviews(epicwork.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, EpicID: epic})
		if err != nil || reviews.Complete || reviews.Binding != nil || len(reviews.Records) != 0 {
			t.Fatalf("disabled recovery changed or counted the landing review: %+v, %v", reviews, err)
		}
		taskView, _ := lifecycleResult(t, executeCommandForTest(root, "--json", "show", task), "issue.show")
		if brief := taskView["approved_brief"].(map[string]any); brief["commit"] != originalCommit {
			t.Fatalf("disabled run changed the governing brief: %v", brief)
		}
		if _, err := epicrun.RequireCurrent(q, root, epic, original.ID); err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("recovered run granted permission: %v", err)
		}
		before := startEventCount(t, root)
		status, _ := lifecycleResult(t, executeCommandForTest(root, "--json", "status"), "project.status")
		found := false
		for _, raw := range status["needs_you"].([]any) {
			item := raw.(map[string]any)
			found = found || item["kind"] == "accept" && strings.Contains(item["summary"].(string), subtask) && strings.Contains(item["summary"].(string), "Changed requirement in disabled run")
		}
		if !found {
			t.Fatalf("disabled run hid lapsed subtask acceptance: %v", status)
		}
		refused := executeCommandForTest(root, "--json", "issue", "transition", subtask, "--to", "in_progress", "--actor", "agent:builder", "--idempotency-key", "subtask-start")
		assertJSONFailureCode(t, refused.stderr, "issue.transition", "transition-not-permitted")
		if !strings.Contains(refused.stderr, "task-accepted") || startEventCount(t, root) != before {
			t.Fatalf("disabled run permitted lapsed subtask: %#v", refused)
		}
		planned, _ := lifecycleResult(t, executeCommandForTest(root, "--json", "next", "--epic", epic), "next.get")
		if planned["task"] != nil || planned["kind"] != "none" {
			t.Fatalf("disabled run offered ordinary work: %v", planned)
		}
		entry := planned["queue"].([]any)[0].(map[string]any)
		if entry["id"] != task || entry["run_state"] != "disabled" || entry["target"].(map[string]any)["branch"] != original.Branch {
			t.Fatalf("disabled run target lost: %v", entry)
		}
		r := executeCommandForTest(root, "--json", "epic", "pre-approve", epic, "--actor", "human:mark", "--reason", "Try again")
		if r.err == nil || !strings.Contains(r.stderr, "disabled") || startEventCount(t, root) != before {
			t.Fatalf("recovered pre-approval allowed: %#v", r)
		}
	}
	assertDisabled(f.workspace)
	before := startEventCount(t, f.workspace)
	for _, args := range [][]string{
		{"start", "--idempotency-key", "disabled-start"},
		{"check", "--idempotency-key", "disabled-check"},
		{"handoff", "--idempotency-key", "disabled-handoff", "--pr", "https://github.com/example/practice/pull/63"},
	} {
		command := append([]string{"--json"}, args...)
		command = append(command, "--hold", hold, "--actor", "agent:builder")
		refused := f.run(command...)
		if refused.err == nil || !strings.Contains(refused.stderr, "disabled") || !strings.Contains(refused.stderr, original.Branch) || startEventCount(t, f.workspace) != before {
			t.Fatalf("disabled run %s escaped to ordinary work: %#v", args[0], refused)
		}
		if args[0] == "check" {
			assertJSONFailureCode(t, refused.stderr, "check.execute", "transition-not-permitted")
		}
	}
	archive := filepath.Join(t.TempDir(), "pre-approval.zip")
	lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
	imported := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported, "--json", "export", "import", archive, "--repository", imported, "--idempotency-key", "pre-approval-import"), "export.import")
	assertDisabled(imported)
	backupFixture := newBackupFixture(t)
	backupFixture.setTarget(backupFixture.target)
	decodeBackupSuccess(t, backupFixture.backup(f.workspace, "--json"))
	projectID, err := config.ReadProjectIdentity(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	restored := backupFixture.restoreWorkspace(projectID)
	decodeRestoreSuccess(t, backupFixture.restore(restored, "--json"))
	assertDisabled(restored)
	// Withdrawal remains available even in a normal build.
	lifecycleResult(t, executeCommandForTest(restored, "--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Withdraw restored run"), "epic.withdraw")
	runFIDCommand(t, restored, "rebuild")
	shown, _ := lifecycleResult(t, executeCommandForTest(restored, "--json", "show", epic), "issue.show")
	if shown["pre_approval"].(map[string]any)["state"] != "withdrawn" {
		t.Fatalf("withdrawal lost after rebuild: %v", shown)
	}
	// The recovered ordinary hold predates withdrawal and has no run
	// receipt. A normal build must still retain the signed task target.
	shown, _ = lifecycleResult(t, executeCommandForTest(restored, "--json", "show", task), "issue.show")
	if target, ok := shown["target"].(map[string]any); !ok || target["run_id"] != original.ID || target["branch"] != original.Branch {
		t.Fatalf("withdrawn run task lost its target in a normal build: %v", shown)
	}
	planned, _ := lifecycleResult(t, executeCommandForTest(restored, "--json", "next", "--epic", epic), "next.get")
	if planned["kind"] != "none" || planned["task"] != nil {
		t.Fatalf("withdrawn run offered ordinary work: %v", planned)
	}
}
