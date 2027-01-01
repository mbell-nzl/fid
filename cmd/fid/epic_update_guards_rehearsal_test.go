//go:build fid_epic_rehearsal

package main

import (
	"encoding/json"
	"path/filepath"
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
		{"check-definition", "work.go", "protected path"},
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
			switch tc.name {
			case "protected":
				main = changePreApprovalPaths(t, m.f, `[".fid.toml", "protected/**"]`, `[".fid.toml", "protected/**", "work.go"]`)
			case "check-definition":
				path := filepath.Join(m.f.workspace, ".fid.toml")
				raw := string(mustReadCommandFile(t, path))
				writeBackupTestFile(t, path, strings.Replace(raw, "defined_by = ['Makefile']", "defined_by = ['Makefile', 'work.go']", 1))
				main = policyCommit(t, m.f.workspace)
			case "plan-document":
				lifecycleResult(t, m.f.run("--json", "issue", "update", second, "--spec-md", tc.path, "--actor", "human:mark", "--idempotency-key", "new-brief"), "issue.update")
			}
			setHistoricalMain(t, m, main)
			if tc.name != "check-definition" {
				renewUpdateApproval(t, m)
			}
			tree, err := epicmerge.InspectUpdateTree(m.f.workspace, base, main)
			if err != nil || !slices.Equal(tree.Conflicts, []string{tc.path}) {
				t.Fatalf("fixture did not create the expected conflict: %+v, %v", tree, err)
			}
			if tc.name != "check-definition" {
				assertConflictRepairReplayRefused(t, m, base, main, tree.Tree, tc.path, tc.want)
			}
			update := func() commandExecutionResult {
				return runEpicLoopCommand(m, newEpicUpdateCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop")
			}
			before := startEventCount(t, m.f.workspace)
			m.remote["git/ref/heads/trunk"] = practiceBranchRef("trunk", m.request.Base)
			if stale := update(); stale.err == nil || !strings.Contains(stale.stderr, "default branch tip changed") || startEventCount(t, m.f.workspace) != before {
				t.Fatalf("unconfirmed conflict was accepted or recorded: %+v", stale)
			}
			assertRunCurrent(t, m)
			m.remote["git/ref/heads/trunk"] = practiceBranchRef("trunk", main)
			refused := update()
			if refused.err == nil || !strings.Contains(refused.stderr, tc.want) || !strings.Contains(refused.stderr, tc.path) {
				t.Fatalf("protected conflict failed for another reason: %+v", refused)
			}
			assertRunStopped(t, m, tc.want, tc.path, main, base, "fid epic withdraw")
			if startEventCount(t, m.f.workspace) != before+1 {
				t.Fatal("restricted conflict must record only its stop")
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %+v", rebuilt)
			}
			assertRunStopped(t, m, tc.want, tc.path, main, base, "fid epic withdraw")
			assertRestrictedConflictEvidence(t, m, base, main, tree.Tree, tc.path)
			if tc.name == "plan-document" {
				assertStopRecovered(t, m, tc.path, "fid epic withdraw")
				assertRestrictedConflictReplayRefused(t, m)
			}
			assertRestrictedRunWithdrawal(t, m)
		})
	}
}

func assertRestrictedConflictEvidence(t *testing.T, m *epicPermitFixture, base, main, tree, path string) {
	t.Helper()
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, q)
	stop, err := epicrun.ActiveObservedStopOfKind(q, m.request.Target.RunID, epicrun.RestrictedUpdate)
	if err != nil || stop == nil || stop.Conflict == nil || stop.Epic.Commit != base || stop.Default.Commit != main ||
		stop.Conflict.Tree != tree || !slices.Equal(policy.PathsFromBytes(stop.Conflict.PathBytes), []string{path}) {
		t.Fatalf("restricted update lost its inspected conflict: %+v, %v", stop, err)
	}
	run, err := epicrun.Open(q)
	if err != nil || run == nil {
		t.Fatalf("read original run: %+v, %v", run, err)
	}
	approvals, err := epicrun.ReadReapprovals(q, stop.RunID)
	if err != nil || stop.ApprovalID != epicrun.Approved(*run, approvals).ApprovalID {
		t.Fatalf("restricted update lost its approval: %+v, %v", stop, err)
	}
}

func assertRestrictedConflictReplayRefused(t *testing.T, m *epicPermitFixture) {
	t.Helper()
	for _, file := range mustJournalPaths(t, m.f.workspace) {
		original := mustReadCommandFile(t, file)
		lines := splitJournalLines(original)
		for i, line := range lines {
			var event journal.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			if event.EventType != "epic.run-stopped" {
				continue
			}
			var stop epicrun.ObservedStop
			if err := json.Unmarshal([]byte(event.Effects[0].Values["record_json"].(string)), &stop); err != nil {
				t.Fatal(err)
			}
			// Each replacement must fail for the altered observation, even
			// though the rest of the historical run and event is unchanged.
			altered := stop
			conflict := *stop.Conflict
			conflict.PathBytes = policy.PathBytes([]string{"unrestricted.md"})
			altered.Conflict = &conflict
			event.Effects[0].Values["record_json"] = encodeTestJSON(t, altered)
			lines[i] = mergeAdmissionJSON(t, event)
			assertInvalidConflictReplay(t, m, file, original, lines, "matching path restriction")
			event.Effects[0].Values["record_json"] = encodeTestJSON(t, stop)
			event.CommandName = "merge.epic-verify"
			lines[i] = mergeAdmissionJSON(t, event)
			assertInvalidConflictReplay(t, m, file, original, lines, "requires an epic update inspection")
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild restored journal: %+v", rebuilt)
			}
			return
		}
	}
	t.Fatal("journal lacks the restricted update stop")
}

func assertInvalidConflictReplay(t *testing.T, m *epicPermitFixture, file string, original []byte, lines []string, want string) {
	t.Helper()
	writeBackupTestFile(t, file, strings.Join(lines, "\n")+"\n")
	_, err := journal.RebuildWorkspace(m.f.workspace, fidmigrations.FS)
	writeBackupTestFile(t, file, string(original))
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("replay wanted refusal %q: %v", want, err)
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
	for _, edit := range []bool{true, false} {
		t.Run(map[bool]string{true: "edited", false: "inherited"}[edit], func(t *testing.T) {
			t.Parallel()
			testRepairPlanDocument(t, edit)
		})
	}
}

func testRepairPlanDocument(t *testing.T, edit bool) {
	t.Helper()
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
	head := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	if edit {
		head = reportCommit(t, m.f, path)
	}
	pr := &github.PullRequest{Number: 64, URL: "https://github.com/example/practice/pull/64", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: m.request.Target.Branch, Body: "Altered plan document.\n\n## Rollback\nRevert."}
	lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-check"), "check.execute")
	h, _ := lifecycleResult(t, runEpicTargetHandoff(t, m.f, doneRunner(t, doneeval.GitHubFacts{PR: pr}, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-handoff", "--pr", pr.URL), "task.handoff")
	if !edit {
		assertRunCurrent(t, m)
		lifecycleResult(t, recordReviewTask(t, m.f, reviewInput(), "repair-primary", "agent:reviewer", repair), "review.record")
		return
	}
	assertRunStopped(t, m, repair, "approved plan document", path, "fid epic withdraw")
	before := startEventCount(t, m.f.workspace)
	review := recordReviewTask(t, m.f, reviewInput(), "repair-primary", "agent:reviewer", repair)
	if review.err == nil || !strings.Contains(review.stderr, "approved plan document") || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("restricted repair admitted a review or failed for another reason: %+v", review)
	}
	m.options.TaskID = repair
	m.request.Head, m.request.Base, m.request.PR, m.request.HandoffID = head, base, pr.URL, h["handoff_id"].(string)
	result := runEpicLoopCommand(m, newEpicMergeRecordCommand(m.runner(t)), repair, "--actor", "agent:loop",
		"--handoff", m.request.HandoffID, "--head", head, "--base", base, "--pr", pr.URL,
		"--run-id", m.request.Target.RunID, "--branch", m.request.Target.Branch)
	if result.err == nil || !strings.Contains(result.stderr, "approved plan document") || !strings.Contains(result.stderr, path) || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("repair merge was not refused: %+v", result)
	}
	assertRunStopped(t, m, repair, "approved plan document", path, "fid epic withdraw")
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %+v", rebuilt)
	}
	assertRunStopped(t, m, repair, "approved plan document", path, "fid epic withdraw")
	assertRestrictedRunWithdrawal(t, m)
}

func assertRestrictedRunWithdrawal(t *testing.T, m *epicPermitFixture) {
	t.Helper()
	claim, _ := lifecycleResult(t, m.f.run("--json", "next", "--claim", "--epic", m.epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if claim["kind"] != "none" || claim["hold"] != nil {
		t.Fatalf("restricted run admitted more work: %v", claim)
	}
	before := startEventCount(t, m.f.workspace)
	clear := m.f.run("--json", "merge", "clear", "--actor", "human:mark", "--reason", "CI is green")
	if clear.err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("CI clear removed a restricted run stop: %+v", clear)
	}
	withdrawTestRun(t, m.f, m.epic)
	status, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	if status["epic_run"] != nil {
		t.Fatalf("person could not withdraw the restricted run: %v", status["epic_run"])
	}
	assertPreApprovalPermission(t, m.f, m.epic, m.request.Target.RunID, "withdrawn")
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
