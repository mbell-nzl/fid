//go:build fid_epic_rehearsal

package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestReapprovalRehearsalKeepsRunAndShowsDelta(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	addPlanCriterion(t, f, task, "Unchanged requirement", 1)
	original := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if original.err != nil {
		t.Fatalf("initial approval: %#v", original)
	}
	run := decodeCanonicalResult(t, original.stdout)["run"].(map[string]any)
	runID := run["id"].(string)
	addPlanCriterion(t, f, task, "Added requirement", 2)
	assertPreApprovalPermission(t, f, epic, runID, "paused", task+" criteria changed")
	assertReapprovalStatus(t, f, epic, "fid epic pre-approve "+epic, "send the epic back for a fix, or refuse it")
	reapproved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if reapproved.err != nil {
		t.Fatalf("re-approval: %#v", reapproved)
	}
	preview := strings.Join(strings.Fields(reapproved.stderr), " ")
	for _, want := range []string{runID, task, "Added requirement"} {
		if !strings.Contains(preview, want) {
			t.Fatalf("delta missing %q: %s", want, preview)
		}
	}
	for _, absent := range []string{"Unchanged requirement", "Entire result works", "Planned work"} {
		if strings.Contains(preview, absent) {
			t.Fatalf("delta repeated %q: %s", absent, preview)
		}
	}
	result := decodeCanonicalResult(t, reapproved.stdout)
	if got := result["run"].(map[string]any); got["id"] != runID || got["branch"] != run["branch"] || encodeTestJSON(t, got["base"]) != encodeTestJSON(t, run["base"]) {
		t.Fatalf("re-approval replaced the run: %v", got)
	}
	approval := result["reapproval"].(map[string]any)
	if approval["previous_approval_id"] != runID || approval["actor"] != "human:mark" {
		t.Fatalf("re-approval attribution: %v", approval)
	}
	approvalID := approval["id"].(string)
	assertPreApprovalPermission(t, f, epic, runID, "current")
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	permission, err := epicrun.RequireCurrent(q, f.workspace, epic, runID)
	if err != nil || permission.ApprovalID != approvalID || permission.Plan.Digest != approval["plan"].(map[string]any)["digest"] {
		t.Fatalf("permission did not bind the new approval: %+v, %v", permission, err)
	}
	runFIDCommand(t, f.workspace, "rebuild")
	assertPreApprovalPermission(t, f, epic, runID, "current")
	shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	history := shown["pre_approval"].(map[string]any)["reapprovals"].([]any)
	if len(history) != 1 || history[0].(map[string]any)["id"] != approvalID {
		t.Fatalf("rebuild lost re-approval: %v", history)
	}
}

func TestReapprovalRehearsalBriefChoices(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"previous", "current"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			const path = "docs/brief.md"
			oldCommit := commitPlanDocument(t, f, path, "Unchanged first line\nOriginal instruction\nUnchanged last line\n")
			lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "brief"), "issue.update")
			approveTestEpic(t, f, epic)
			original := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if original.err != nil {
				t.Fatalf("initial approval: %#v", original)
			}
			run := decodeCanonicalResult(t, original.stdout)["run"].(map[string]any)
			runID := run["id"].(string)
			taken := selectionNext(t, f, "agent:builder")
			hold := taken["hold"].(map[string]any)["id"].(string)
			started, _ := lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
			originalBrief := started["approved_brief"].(map[string]any)
			newCommit := commitPlanDocument(t, f, path, "Unchanged first line\nChanged instruction\nUnchanged last line\n")
			runner := preApprovalRunner(t, f, "success")
			before := snapshotWorkspacePersistence(t, f.workspace)
			for _, declined := range []string{
				epic + "\n",
				"no\n" + epic + "\n",
				"yes\n" + epic + "\n",
				"yes current\n",
				"yes current\nno\n",
				"yes current\n" + task + "\n",
			} {
				r := runPreApproval(f, runner, "human:mark", epic, declined, true, true)
				if r.err != nil || !strings.Contains(r.stderr, "cancelled; nothing recorded") || r.stdout != "" {
					t.Fatalf("declined or incomplete confirmation %q: %#v", declined, r)
				}
				if after := snapshotWorkspacePersistence(t, f.workspace); !reflect.DeepEqual(after.journal, before.journal) {
					t.Fatalf("declined or incomplete confirmation %q changed the journal", declined)
				}
			}
			r := runPreApproval(f, runner, "human:mark", epic, "yes "+version+"\n"+epic+"\n", true, true)
			if r.err != nil {
				t.Fatalf("re-approval: %#v", r)
			}
			preview := strings.Join(strings.Fields(r.stderr), " ")
			for _, want := range []string{task, "still counts", "Previous brief", "Current brief", oldCommit, newCommit, "-Original instruction", "+Changed instruction"} {
				if !strings.Contains(preview, want) {
					t.Fatalf("preview missing %q: %s", want, preview)
				}
			}
			for _, absent := range []string{"Unchanged first line", "Unchanged last line", "Entire result works"} {
				if strings.Contains(preview, absent) {
					t.Fatalf("preview repeated %q: %s", absent, preview)
				}
			}
			result := decodeCanonicalResult(t, r.stdout)
			approval := result["reapproval"].(map[string]any)
			confirmed := approval["confirmations"].([]any)
			choice := confirmed[0].(map[string]any)
			brief := choice["brief"].(map[string]any)
			wantCommit, wantID := oldCommit, originalBrief["approval_id"]
			if version == "current" {
				wantCommit, wantID = newCommit, approval["id"]
			}
			if len(confirmed) != 1 || choice["task_id"] != task || choice["counts"] != true || choice["brief_version"] != version || brief["path"] != path || brief["commit"] != wantCommit || brief["approval_id"] != wantID {
				t.Fatalf("recorded confirmation: %v", confirmed)
			}
			assertPreApprovalPermission(t, f, epic, runID, "current")
			assertGoverningBrief(t, f, task, wantCommit, wantID)
			runFIDCommand(t, f.workspace, "rebuild")
			assertGoverningBrief(t, f, task, wantCommit, wantID)
			report, _ := lifecycleResult(t, f.run("--json", "epic", "report", epic), "epic.report")
			reportFact(t, report, "PLAN CHANGES", task, "still counts", version, wantCommit, approval["id"].(string))
			// A second plan change must use the last choice as its previous
			// version, even when that choice predates the last approval.
			addPlanCriterion(t, f, task, "New criterion after first re-approval", 1)
			r = runPreApproval(f, runner, "human:mark", epic, "yes previous\n"+epic+"\n", true, true)
			if r.err != nil {
				t.Fatalf("second re-approval: %#v", r)
			}
			preview = strings.Join(strings.Fields(r.stderr), " ")
			if !strings.Contains(preview, "New criterion after first re-approval") {
				t.Fatalf("second delta missing new criterion: %s", preview)
			}
			for _, absent := range []string{"-Original instruction", "+Changed instruction"} {
				if strings.Contains(preview, absent) {
					t.Fatalf("second delta repeated previously approved change %q: %s", absent, preview)
				}
			}
			assertPreApprovalPermission(t, f, epic, runID, "current")
			assertGoverningBrief(t, f, task, wantCommit, wantID)
		})
	}
}

func assertGoverningBrief(t *testing.T, f *statusFixture, task, commit string, approvalID any) {
	t.Helper()
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	brief := shown["approved_brief"].(map[string]any)
	if brief["commit"] != commit || brief["approval_id"] != approvalID {
		t.Fatalf("governing brief: %v; want %s from %v", brief, commit, approvalID)
	}
}

func TestReapprovalRehearsalCannotRemoveRunTask(t *testing.T) {
	t.Parallel()
	for _, remove := range []string{"move", "cancel"} {
		t.Run(remove, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			runner := preApprovalRunner(t, f, "success")
			original := runPreApproval(f, runner, "human:mark", epic, epic+"\n", true, true)
			if original.err != nil {
				t.Fatalf("initial approval: %#v", original)
			}
			runID := decodeCanonicalResult(t, original.stdout)["run"].(map[string]any)["id"].(string)
			if remove == "move" {
				added, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "Newly approved task", "--lane", "standard", "--actor", "human:mark", "--idempotency-key", "added"), "issue.create")
				task = added["issue"].(map[string]any)["id"].(string)
				r := runPreApproval(f, runner, "human:mark", epic, epic+"\n", true, true)
				if r.err != nil || !strings.Contains(r.stderr, "Newly approved task") {
					t.Fatalf("re-approval did not preview the added task: %#v", r)
				}
				assertPreApprovalPermission(t, f, epic, runID, "current")
				other, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Other epic", "--scheduling", "prioritised", "--actor", "human:mark", "--idempotency-key", "other"), "issue.create")
				otherID := other["issue"].(map[string]any)["id"].(string)
				lifecycleResult(t, f.run("--json", "issue", "move", task, "--epic", otherID, "--reason", "Move task", "--actor", "human:mark", "--idempotency-key", "move"), "issue.move")
			} else {
				lifecycleResult(t, f.run("--json", "issue", "transition", task, "--to", "cancelled", "--actor", "human:mark", "--reason", "Cancel task", "--idempotency-key", "cancel"), "issue.transition")
			}
			assertPreApprovalPermission(t, f, epic, runID, "paused")
			assertReapprovalStatus(t, f, epic, "send the epic back for a fix, or refuse it", "fid epic pre-approve "+epic)
			before := startEventCount(t, f.workspace)
			r := runPreApproval(f, runner, "human:mark", epic, epic+"\n", true, true)
			if r.err == nil || !strings.Contains(r.stderr, "cannot remove "+task+" from the run") || !strings.Contains(r.stderr, "send the epic back for a fix, or refuse it") || strings.Contains(r.stderr, "to re-approve and confirm") || startEventCount(t, f.workspace) != before {
				t.Fatalf("removal refusal: %#v", r)
			}

			q, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = q.Close() }()
			run, err := epicrun.Latest(q, epic)
			if err != nil {
				t.Fatal(err)
			}
			history, err := epicrun.ReadReapprovals(q, run.ID)
			if err != nil {
				t.Fatal(err)
			}
			prior := epicrun.Approved(*run, history)
			plan, err := epicplan.Preview(q, epic)
			if err != nil {
				t.Fatal(err)
			}
			binding, err := epicplan.RunBindingAt(q, epic, f.workspace, run.Base.Commit)
			if err != nil {
				t.Fatal(err)
			}
			forged := epicrun.Reapproval{ID: "ERA-forged-removal", RunID: run.ID, EpicID: epic, PreviousApprovalID: prior.ApprovalID,
				Source: run.Base, Plan: binding, Cancelled: epicrun.CancelledTasks(plan), ProtectedPaths: prior.ProtectedPaths, CI: run.CI,
				InstallIndependent: true, Confirmations: []epicrun.TaskConfirmation{}, Actor: "human:mark", Reason: "Remove task", At: time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)}
			if err := dryRunReapproval(t, q, f, forged); err == nil || !strings.Contains(err.Error(), "cannot remove "+task+" from the run") {
				t.Fatalf("journal admitted removal: %v", err)
			}
		})
	}
}

// Both status presentations must offer a recovery that the command permits.
func assertReapprovalStatus(t *testing.T, f *statusFixture, epic, want, absent string) {
	t.Helper()
	for _, args := range [][]string{{"--json", "status"}, {"status"}} {
		status := f.run(args...)
		output := strings.Join(strings.Fields(status.stdout), " ")
		if status.err != nil || !strings.Contains(output, want) || strings.Contains(output, absent) {
			t.Fatalf("%s for %s: want %q and no %q; got %#v", strings.Join(args, " "), epic, want, absent, status)
		}
	}
}

func encodeTestJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestReapprovalRehearsalRechecksWorkAfterPrompt(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"criterion", "task starts", "withdrawal"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			sub, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "subtask", "--parent", task, "--title", "Subtask", "--actor", "human:mark", "--idempotency-key", "sub"), "issue.create")
			subtask := sub["issue"].(map[string]any)["id"].(string)
			approveTestEpic(t, f, epic)
			runner := preApprovalRunner(t, f, "success")
			original := runPreApproval(f, runner, "human:mark", epic, epic+"\n", true, true)
			if original.err != nil {
				t.Fatalf("initial approval: %#v", original)
			}
			runID := decodeCanonicalResult(t, original.stdout)["run"].(map[string]any)["id"].(string)
			taken := selectionNext(t, f, "agent:builder")
			hold := taken["hold"].(map[string]any)["id"].(string)
			lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
			addPlanCriterion(t, f, task, "First plan edit", 1)
			before := startEventCount(t, f.workspace)
			o := epicwork.PreApprovalOptions{Options: epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Reviewed", Clock: time.Now}, Runner: runner,
				ConfirmChanges: func(p epicwork.PreApprovalPreview) ([]epicwork.TaskAnswer, bool, error) {
					if len(p.Choices) != 1 || p.Choices[0].TaskID != task {
						t.Fatalf("unexpected choices: %+v", p.Choices)
					}
					switch change {
					case "criterion":
						addPlanCriterion(t, f, task, "Changed during prompt", 2)
					case "task starts":
						lifecycleResult(t, f.run("--json", "issue", "transition", subtask, "--to", "in_progress", "--actor", "agent:builder", "--idempotency-key", "start-subtask"), "issue.transition")
					case "withdrawal":
						lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop"), "epic.withdraw")
					}
					return []epicwork.TaskAnswer{{TaskID: task, Counts: true, BriefVersion: "current"}}, true, nil
				}}
			if _, err := epicwork.PreApprove(t.Context(), o); err == nil || !strings.Contains(err.Error(), "changed after preview") {
				t.Fatalf("stale re-approval: %v", err)
			}
			if startEventCount(t, f.workspace) != before+1 {
				t.Fatal("stale preview recorded a re-approval")
			}
			state := "paused"
			if change == "withdrawal" {
				state = "withdrawn"
			}
			assertPreApprovalPermission(t, f, epic, runID, state)
		})
	}
}

func TestReapprovalRehearsalJournalRequiresEveryTaskConfirmation(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	sub, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "subtask", "--parent", task, "--title", "Completed subtask", "--actor", "human:mark", "--idempotency-key", "sub"), "issue.create")
	subtask := sub["issue"].(map[string]any)["id"].(string)
	approveTestEpic(t, f, epic)
	runner := preApprovalRunner(t, f, "success")
	original := runPreApproval(f, runner, "human:mark", epic, epic+"\n", true, true)
	if original.err != nil {
		t.Fatalf("initial approval: %#v", original)
	}
	var run epicrun.Record
	if err := json.Unmarshal([]byte(encodeTestJSON(t, decodeCanonicalResult(t, original.stdout)["run"])), &run); err != nil {
		t.Fatal(err)
	}
	taken := selectionNext(t, f, "agent:builder")
	hold := taken["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	lifecycleResult(t, f.run("--json", "issue", "transition", subtask, "--to", "in_progress", "--actor", "agent:builder", "--idempotency-key", "start-subtask"), "issue.transition")
	lifecycleResult(t, f.run("--json", "issue", "transition", subtask, "--to", "done", "--actor", "agent:builder", "--idempotency-key", "finish-subtask"), "issue.transition")
	addPlanCriterion(t, f, task, "Changed plan", 1)

	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	binding, err := epicplan.RunBindingAt(q, epic, f.workspace, run.Base.Commit)
	if err != nil {
		t.Fatal(err)
	}
	const approvalID = "ERA-forged"
	brief := epicplan.ApprovedBrief{ApprovalID: approvalID}
	at := time.Now().UTC().Truncate(time.Second)
	a := epicrun.Reapproval{ID: approvalID, RunID: run.ID, EpicID: epic, PreviousApprovalID: run.ID, Source: run.Base,
		Plan: binding, Cancelled: []string{}, ProtectedPaths: run.ProtectedPaths, CI: run.CI, InstallIndependent: true,
		Actor: "human:mark", Reason: "Reviewed", At: at.Format(time.RFC3339),
		Confirmations: []epicrun.TaskConfirmation{
			{TaskID: subtask, Counts: true, BriefVersion: "current", Brief: brief},
			{TaskID: task, Counts: true, BriefVersion: "current", Brief: brief},
		}}
	probe := func(record epicrun.Reapproval) error {
		return dryRunReapproval(t, q, f, record)
	}
	if err := probe(a); err != nil {
		t.Fatalf("valid confirmation record rejected: %v", err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*epicrun.Reapproval)
		want   string
	}{
		{"missing built task", func(a *epicrun.Reapproval) { a.Confirmations = a.Confirmations[1:] }, "confirmation for every"},
		{"missing started task", func(a *epicrun.Reapproval) { a.Confirmations = a.Confirmations[:1] }, "confirmation for every"},
		{"counts false", func(a *epicrun.Reapproval) { a.Confirmations[0].Counts = false }, "confirmation differs"},
		{"duplicate task", func(a *epicrun.Reapproval) { a.Confirmations[1] = a.Confirmations[0] }, "confirmation differs"},
		{"forged brief", func(a *epicrun.Reapproval) { a.Confirmations[0].Brief.ApprovalID = run.ID }, "confirmation differs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := a
			candidate.Confirmations = append([]epicrun.TaskConfirmation(nil), a.Confirmations...)
			tc.mutate(&candidate)
			if err := probe(candidate); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("forged re-approval: %v; want %q", err, tc.want)
			}
		})
	}
	before := startEventCount(t, f.workspace)
	for _, answers := range [][]epicwork.TaskAnswer{
		nil,
		{{TaskID: subtask, Counts: false, BriefVersion: "current"}, {TaskID: task, Counts: true, BriefVersion: "current"}},
	} {
		o := epicwork.PreApprovalOptions{Options: epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Reviewed", Clock: time.Now}, Runner: runner,
			ConfirmChanges: func(epicwork.PreApprovalPreview) ([]epicwork.TaskAnswer, bool, error) { return answers, true, nil }}
		if _, err := epicwork.PreApprove(t.Context(), o); err == nil || startEventCount(t, f.workspace) != before {
			t.Fatalf("domain accepted incomplete confirmations %v: %v", answers, err)
		}
	}
	for _, answer := range []string{"yes current\n" + epic + "\n", "yes current\nyes current\n"} {
		r := runPreApproval(f, runner, "human:mark", epic, answer, true, true)
		if r.err != nil || !strings.Contains(r.stderr, "cancelled; nothing recorded") || startEventCount(t, f.workspace) != before {
			t.Fatalf("incomplete approval: %#v", r)
		}
	}
	r := runPreApproval(f, runner, "human:mark", epic, "yes current\nyes current\n"+epic+"\n", true, true)
	if r.err != nil {
		t.Fatalf("complete confirmation: %#v", r)
	}
	confirmed := decodeCanonicalResult(t, r.stdout)["reapproval"].(map[string]any)["confirmations"].([]any)
	if len(confirmed) != 2 || confirmed[0].(map[string]any)["task_id"] != subtask || confirmed[1].(map[string]any)["task_id"] != task {
		t.Fatalf("recorded confirmations: %v", confirmed)
	}
}
