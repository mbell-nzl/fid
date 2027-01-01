//go:build fid_epic_rehearsal

package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalProtectedConflictRepairRefused(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, path, want string
	}{
		{"protected", "work.go", "protected path"},
		{"plan-document", "docs/brief.md", "approved plan document"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, second := epicMergePairWithWork(t, func(f *statusFixture) string {
				return reportCommit(t, f, tc.path)
			})
			base := recordEpicHistoryMerge(t, m)
			identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
			main := commitPlanDocument(t, m.f, tc.path, "Independent main work\n")
			// A person can renew the plan while an earlier task is already
			// in the epic. The earlier change now conflicts with a path
			// that is protected under the renewed approval.
			if tc.name == "protected" {
				main = changePreApprovalPaths(t, m.f, `[".fid.toml", "protected/**"]`, `[".fid.toml", "protected/**", "work.go"]`)
			} else {
				lifecycleResult(t, m.f.run("--json", "issue", "update", second, "--spec-md", tc.path, "--actor", "human:mark", "--idempotency-key", "new-brief"), "issue.update")
			}
			setHistoricalMain(t, m, main)
			renewUpdateApproval(t, m)
			tree, err := epicmerge.InspectUpdateTree(m.f.workspace, base, main)
			if err != nil || !slices.Equal(tree.Conflicts, []string{tc.path}) {
				t.Fatalf("fixture did not create the expected conflict: %+v, %v", tree, err)
			}
			before := startEventCount(t, m.f.workspace)
			refused := runEpicLoopCommand(m, newEpicUpdateCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop")
			if refused.err == nil || !strings.Contains(refused.stderr, tc.want) || !strings.Contains(refused.stderr, tc.path) || startEventCount(t, m.f.workspace) != before {
				t.Fatalf("protected conflict created work or failed for another reason: %+v", refused)
			}
			assertConflictRepairReplayRefused(t, m, base, main, tree.Tree, tc.path, tc.want)
		})
	}
}

func renewUpdateApproval(t *testing.T, m *epicPermitFixture) {
	t.Helper()
	renewed := runPreApproval(m.f, preApprovalRunner(t, m.f, "success"), "human:mark", m.epic, "yes current\n"+m.epic+"\n", true, true)
	if renewed.err != nil || renewed.stdout == "" {
		t.Fatalf("renew approval: %+v", renewed)
	}
	assertPreApprovalPermission(t, m.f, m.epic, m.request.Target.RunID, "current")
}

func assertConflictRepairReplayRefused(t *testing.T, m *epicPermitFixture, base, main, tree, path, want string) {
	t.Helper()
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, q)
	run, err := epicrun.RequireCurrent(q, m.f.workspace, m.epic, m.request.Target.RunID)
	if err != nil {
		t.Fatal(err)
	}
	source := "actions/runs?head_sha=" + main + "&per_page=100&page=1&branch=trunk&event=push"
	ci := m.remote[source].(map[string]any)["runs"].([]github.WorkflowRun)
	repair := epicrun.Repair{RunID: run.ID, ApprovalID: run.ApprovalID, Actor: "agent:loop", CI: ci,
		Update: epicrun.Update{EpicID: m.epic, Base: base, Main: policy.Source{Ref: "origin/trunk", Commit: main}, Tree: tree, Conflicts: []string{path}, RepairID: "FID-probe", Reason: "Resolve conflict"}}
	if err := epicmerge.AdmitRepair(q, repair); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), path) {
		t.Fatalf("offline repair admission accepted protected conflict: %v", err)
	}
}

func TestPreApprovalRehearsalRepairPlanDocumentEditRefused(t *testing.T) {
	t.Parallel()
	const path = "docs/brief.md"
	m, second := epicMergePair(t)
	base := recordEpicHistoryMerge(t, m)
	identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
	main := commitPlanDocument(t, m.f, path, "Approved plan document\n")
	setHistoricalMain(t, m, main)
	lifecycleResult(t, m.f.run("--json", "issue", "update", second, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "new-brief"), "issue.update")
	renewUpdateApproval(t, m)
	repair := requestCleanUpdateRepair(t, m, base, main)
	hold := claimReportTask(t, m.f, m.epic, repair)
	lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-start"), "task.start")
	identityGit(t, m.f.workspace, "checkout", "--detach", base)
	runGitForTest(t, m.f.workspace, "merge", "--no-ff", "--no-edit", main)
	head := reportCommit(t, m.f, path)
	pr := &github.PullRequest{Number: 64, URL: "https://github.com/example/practice/pull/64", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: m.request.Target.Branch, Body: "Altered plan document.\n\n## Rollback\nRevert."}
	lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-check"), "check.execute")
	h, _ := lifecycleResult(t, runEpicTargetHandoff(t, m.f, doneRunner(t, doneeval.GitHubFacts{PR: pr}, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-handoff", "--pr", pr.URL), "task.handoff")
	lifecycleResult(t, recordReviewTask(t, m.f, reviewInput(), "repair-primary", "agent:reviewer", repair), "review.record")
	separate := reviewInput()
	separate["stream"] = "separate"
	separate["reviewer"].(map[string]any)["session_id"] = "repair-separate"
	lifecycleResult(t, recordReviewTask(t, m.f, separate, "repair-separate", "agent:reviewer", repair), "review.record")
	judge := judgeInput("MERGE")
	delete(judge, "lane_raise")
	judge["reviewer"].(map[string]any)["session_id"] = "repair-judge"
	lifecycleResult(t, recordReviewTask(t, m.f, judge, "repair-judge", "agent:sol-judge", repair), "review.record")
	m.options.TaskID = repair
	m.request.Head, m.request.Base, m.request.PR, m.request.HandoffID = head, base, pr.URL, h["handoff_id"].(string)
	m.refuseInitial(t, "approved plan document", path)
}

func requestCleanUpdateRepair(t *testing.T, m *epicPermitFixture, base, main string) string {
	t.Helper()
	request := mergework.UpdateRequest{Early: "Confirmed required CI failure on the clean update PR", Repair: true, Base: base, Main: main}
	plan, err := mergework.PlanEpicUpdate(t.Context(), m.options, m.epic, m.request.Target.RunID, request, m.runner(t))
	if err != nil || plan.State != "repair" || plan.Update.RepairID == "" || len(plan.Update.Conflicts) != 0 {
		t.Fatalf("expected clean update repair: %+v, %v", plan, err)
	}
	return plan.Update.RepairID
}

func TestPreApprovalRehearsalWithdrawnRepairCancellation(t *testing.T) {
	t.Parallel()
	m, second := epicMergePair(t)
	base := recordEpicHistoryMerge(t, m)
	identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
	main := reportCommit(t, m.f, "independent.md")
	setHistoricalMain(t, m, main)
	repair := requestCleanUpdateRepair(t, m, base, main)
	assertRepairImmutable(t, m, repair, second)
	withdrawTestRun(t, m.f, m.epic)
	cancel := func(actor string) commandExecutionResult {
		return m.f.run("--json", "issue", "transition", repair, "--to", "cancelled", "--actor", actor, "--reason", "Unused after withdrawal")
	}
	before := startEventCount(t, m.f.workspace)
	if denied := cancel("agent:builder"); denied.err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("agent cancelled withdrawn repair: %+v", denied)
	}
	lifecycleResult(t, cancel("human:mark"), "issue.transition")
	assertCancelled := func() {
		t.Helper()
		shown, _ := lifecycleResult(t, m.f.run("--json", "show", repair), "issue.show")
		if shown["issue"].(map[string]any)["status"] != "cancelled" || shown["epic_repair"].(map[string]any)["run_id"] != m.request.Target.RunID {
			t.Fatalf("cancelled repair lost its status or run: %v", shown)
		}
	}
	assertCancelled()
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild after withdrawn repair cancellation: %+v", rebuilt)
	}
	assertCancelled()
}

func assertRepairImmutable(t *testing.T, m *epicPermitFixture, repair, second string) {
	t.Helper()
	for _, args := range [][]string{
		{"issue", "transition", repair, "--to", "cancelled", "--actor", "human:mark", "--reason", "Stop only the repair"},
		{"issue", "ac", "add", repair, "--text", "Change the scope", "--ordinal", "2", "--actor", "agent:builder", "--idempotency-key", "repair-extra-criterion"},
		{"link", "add", repair, "blocks", second, "--from-type", "issue", "--to-type", "issue", "--actor", "agent:builder", "--idempotency-key", "repair-blocker"},
	} {
		before := startEventCount(t, m.f.workspace)
		got := m.f.run(append([]string{"--json"}, args...)...)
		if got.err == nil || !strings.Contains(got.stderr, "belongs to epic run") || startEventCount(t, m.f.workspace) != before {
			t.Fatalf("repair scope edit %v was accepted or refused by the wrong guard: %+v", args, got)
		}
	}
}

func assertRepairCreationReplay(t *testing.T, root, repair string) {
	t.Helper()
	for _, file := range mustJournalPaths(t, root) {
		original := mustReadCommandFile(t, file)
		lines := splitJournalLines(original)
		for i, line := range lines {
			var event journal.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			if event.EventType != journal.EpicRepairFamily || event.Aggregate.ID != repair {
				continue
			}
			defer writeBackupTestFile(t, file, string(original))
			event.Effects[0].Values["title"] = "Alter the recorded repair's work item"
			lines[i] = mergeAdmissionJSON(t, event)
			writeBackupTestFile(t, file, strings.Join(lines, "\n")+"\n")
			if _, err := journal.RebuildWorkspace(root, fidmigrations.FS); err == nil || !strings.Contains(err.Error(), "must create only its own Assured work item") {
				t.Fatalf("replay accepted altered repair creation: %v", err)
			}
			return
		}
	}
	t.Fatal("imported journal lacks repair creation")
}
