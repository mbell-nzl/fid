//go:build fid_epic_rehearsal

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalCleanEpicUpdateReceipt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	start := m.request.Base
	base := recordEpicHistoryMerge(t, m)
	identityGit(t, m.f.workspace, "checkout", "--detach", start)
	main := reportCommit(t, m.f, "independent.md")
	setHistoricalMain(t, m, main)
	before := startEventCount(t, m.f.workspace)
	redPath := "actions/runs?head_sha=" + main + "&per_page=100&page=1&branch=trunk&event=push"
	red := m.remote[redPath].(map[string]any)["runs"].([]github.WorkflowRun)
	red[0].Status, red[0].Conclusion = "in_progress", ""
	waiting, _ := lifecycleResult(t, runEpicLoopCommand(m, newEpicUpdateCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop"), "merge.epic-update")
	if waiting["state"] != "waiting" || waiting["update"] != nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("pending main CI did not wait without creating work: %v", waiting)
	}
	red[0].Status, red[0].Conclusion = "completed", "failure"
	if _, err := mergework.PlanEpicUpdate(ctx, m.options, m.epic, m.request.Target.RunID, mergework.UpdateRequest{}, m.runner(t)); err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("red main was accepted: %v", err)
	}
	m.greenDefault(t, main)
	plan, err := mergework.PlanEpicUpdate(ctx, m.options, m.epic, m.request.Target.RunID, mergework.UpdateRequest{}, m.runner(t))
	if err != nil || plan.State != "clean" || plan.Update.Main.Commit != main || plan.Update.Base != base {
		t.Fatalf("clean update plan = %+v, %v", plan, err)
	}
	preview, _ := lifecycleResult(t, runEpicLoopCommand(m, newEpicUpdateCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop"), "merge.epic-update")
	update := preview["update"].(map[string]any)
	if update["main"].(map[string]any)["ref"] != "origin/trunk" || update["main"].(map[string]any)["commit"] != main {
		t.Fatalf("update proposal missing pinned source: %v", update)
	}
	head := practiceHistoryCommit(t, m, plan.Update.Tree, "Bring main in", base, main)
	m.request.Base, m.request.Head, m.request.HandoffID = base, head, ""
	m.request.PR = "https://github.com/example/practice/pull/64"
	m.facts = doneeval.GitHubFacts{PR: &github.PullRequest{Number: 64, URL: m.request.PR, State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: m.request.Target.Branch}}
	m.tree = plan.Update.Tree
	m.remote = m.greenResponses(t)
	m.greenDefault(t, main)
	m.options.TaskID = m.epic
	before = startEventCount(t, m.f.workspace)
	edited := m.request
	edited.Head = practiceHistoryCommit(t, m, base+"^{tree}", "Omit main's change", base, main)
	if _, err := mergework.RecordCleanEpicUpdate(ctx, m.options, edited, "", m.runner(t)); err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("edited tree got clean permission: %v", err)
	}
	wrongParents := m.request
	wrongParents.Head = practiceHistoryCommit(t, m, m.tree, "Wrong parent order", main, base)
	if _, err := mergework.RecordCleanEpicUpdate(ctx, m.options, wrongParents, "", m.runner(t)); err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("wrong parent order got clean permission: %v", err)
	}
	red = m.remote[redPath].(map[string]any)["runs"].([]github.WorkflowRun)
	red[0].Conclusion = "failure"
	if _, err := mergework.RecordCleanEpicUpdate(ctx, m.options, m.request, "", m.runner(t)); err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("red main got clean update permission: %v", err)
	}
	m.greenDefault(t, main)
	recorded, _ := lifecycleResult(t, runEpicLoopCommand(m, newEpicMergeRecordCommand(m.runner(t)), m.epic, "--actor", "agent:loop",
		"--handoff", "", "--head", head, "--base", base, "--pr", m.request.PR, "--run-id", m.request.Target.RunID, "--branch", m.request.Target.Branch), "merge.epic-record")
	if got := recorded["permit"].(map[string]any)["update"]; !reflect.DeepEqual(got, update) {
		t.Fatalf("update receipt differs from the entire proposal: got %v, want %v", got, update)
	}
	raw, err := json.Marshal(recorded)
	if err != nil {
		t.Fatal(err)
	}
	var attempt epicmerge.Attempt
	if err := json.Unmarshal(raw, &attempt); err != nil || !attempt.Permit.CleanUpdate() || len(attempt.Permit.ReviewIDs) != 0 {
		t.Fatalf("clean update attempt = %+v, %v", attempt, err)
	}
	if _, err := mergework.RecordCleanEpicUpdate(ctx, m.options, m.request, "", m.runner(t)); err == nil {
		t.Fatal("second send was permitted")
	}
	status, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	pending := status["epic_updates"].([]any)[0].(map[string]any)
	if pending["observation"] != nil || pending["attempt"].(map[string]any)["id"] != attempt.ID {
		t.Fatalf("pending clean update isn't recoverable: %v", pending)
	}
	merged := practiceHistoryCommit(t, m, m.tree, "Merge update PR", base, head)
	m.mergedResponse(attempt)
	m.remote["pr"].(map[string]any)["mergeCommit"] = map[string]any{"oid": merged}
	m.remote["git/commits/"+merged] = map[string]any{"sha": merged, "tree": m.tree, "parents": []string{base, head}}
	m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, merged)
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic || observed.Commit.SHA != merged {
		t.Fatalf("update observation = %+v, %v", observed, err)
	}
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/"+m.request.Target.Branch, merged)
	if err := mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t)); err != nil {
		t.Fatalf("accounted update was refused: %v", err)
	}
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	report := m.f.run("epic", "report", m.epic)
	if report.err != nil || !strings.Contains(report.stdout, "clean update") || !strings.Contains(report.stdout, merged[:8]) {
		t.Fatalf("missing update in report: %#v", report)
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
	assertUpdateRecovery(t, m)
}

func TestPreApprovalRehearsalConflictingEpicUpdateRepair(t *testing.T) {
	t.Parallel()
	t.Run("combined", func(t *testing.T) {
		t.Parallel()
		testEpicUpdateRepair(t, "combined")
	})
	t.Run("take-epic", func(t *testing.T) {
		t.Parallel()
		testEpicUpdateRepair(t, "take-epic")
	})
	t.Run("take-epic-binary", func(t *testing.T) {
		t.Parallel()
		testEpicUpdateRepair(t, "take-epic-binary")
	})
	t.Run("take-main", func(t *testing.T) {
		t.Parallel()
		testEpicUpdateRepair(t, "take-main")
	})
	t.Run("missing-pin-in-head", func(t *testing.T) {
		t.Parallel()
		testEpicUpdateRepair(t, "missing-pin-in-head")
	})
	t.Run("missing-pin-on-main", func(t *testing.T) {
		t.Parallel()
		testEpicUpdateRepair(t, "missing-pin-on-main")
	})
}

func TestPreApprovalRehearsalTreeNeutralSemanticRepair(t *testing.T) {
	t.Parallel()
	testEpicUpdateRepair(t, "semantic")
}

func TestPreApprovalRehearsalUneditedUpdateRepair(t *testing.T) {
	t.Parallel()
	testEpicUpdateRepair(t, "unedited")
}

func TestPreApprovalRehearsalSemanticRepairRetainsIncomingPaths(t *testing.T) {
	t.Parallel()
	testEpicUpdateRepair(t, "semantic-with-main")
}

func testEpicUpdateRepair(t *testing.T, scenario string) {
	t.Helper()
	ctx := context.Background()
	binaryConflict := scenario == "take-epic-binary"
	takeEpic := scenario == "take-epic" || binaryConflict
	takeMain := scenario == "take-main"
	mixed := scenario == "semantic-with-main"
	unedited := scenario == "unedited"
	semantic := scenario == "semantic" || mixed
	// The neutral repairs change a Go path relative to Git's automatic
	// merge even though the base-to-head diff is empty.
	neutral := takeEpic || scenario == "semantic"
	pathChecks := neutral || mixed || unedited
	var marker, path string
	var edits []func(string) string
	if pathChecks {
		marker = filepath.Join(t.TempDir(), "allow-path-check")
		writeBackupTestFile(t, marker, "pass")
		path = "work.go"
		if semantic {
			path = "duplicate.go"
		} else if unedited {
			path = "incoming.go"
		}
		edits = append(edits, func(policy string) string {
			return strings.ReplaceAll(policy, "checks = ['unit']", "checks = ['unit', 'repair-path']") +
				fmt.Sprintf("\n[checks.repair-path]\nrun = ['test', '-f', '%s']\ntimeout = '1m'\nwhen_changed = ['**/%s']\n", marker, path)
		})
		if mixed {
			edits = append(edits, func(policy string) string {
				return strings.ReplaceAll(policy, "checks = ['unit', 'repair-path']", "checks = ['unit', 'repair-path', 'incoming-path']") +
					"\n[checks.incoming-path]\nrun = ['true']\ntimeout = '1m'\nwhen_changed = ['**/incoming.go']\n"
			})
		}
	}
	const helper = "package practice\n\nfunc helper() int { return 1 }\n"
	m, nextTask := epicMergePairWithWork(t, func(f *statusFixture) string {
		if semantic {
			writeBackupTestFile(t, filepath.Join(f.workspace, "work.go"), helper)
			identityGit(t, f.workspace, "add", "work.go")
			runGitForTest(t, f.workspace, "commit", "-qm", "Add epic helper")
			return strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
		}
		if binaryConflict {
			writeBackupTestFile(t, filepath.Join(f.workspace, "work.go"), "epic\x00binary\n")
			writeBackupTestFile(t, filepath.Join(f.workspace, "other.go"), "Task work\n")
			runGitForTest(t, f.workspace, "add", "work.go", "other.go")
			runGitForTest(t, f.workspace, "commit", "-qm", "Add binary conflict candidate")
			return strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
		}
		return reportCommit(t, f, "work.go", "other.go")
	}, edits...)
	mainBase := m.request.Base
	base := recordEpicHistoryMerge(t, m)
	identityGit(t, m.f.workspace, "checkout", "--detach", mainBase)
	mainPath, mainContent := "work.go", "main's version\n"
	if semantic {
		mainPath, mainContent = "duplicate.go", helper
	} else if unedited {
		mainPath, mainContent = "incoming.go", "package practice\nconst incoming = 1\n"
	} else if binaryConflict {
		mainContent = "main\x00binary\n"
	}
	if mixed {
		writeBackupTestFile(t, filepath.Join(m.f.workspace, "incoming.go"), "package practice\n\nconst incoming = 1\n")
		identityGit(t, m.f.workspace, "add", "incoming.go")
	}
	writeBackupTestFile(t, filepath.Join(m.f.workspace, mainPath), mainContent)
	identityGit(t, m.f.workspace, "add", mainPath)
	runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Independent main work")
	main := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	setHistoricalMain(t, m, main)
	request := mergework.UpdateRequest{}
	conflicts := []string{"work.go"}
	if semantic {
		request = mergework.UpdateRequest{Early: "Remove the duplicate helper before the next task", Repair: true, Base: base, Main: main}
		conflicts = []string{}
	} else if unedited {
		request = mergework.UpdateRequest{Early: "Confirmed required CI failure on the clean update PR", Repair: true, Base: base, Main: main}
		conflicts = []string{}
	}
	plan, err := mergework.PlanEpicUpdate(ctx, m.options, m.epic, m.request.Target.RunID, request, m.runner(t))
	if err != nil || plan.State != "repair" || plan.Update.RepairID == "" || !reflect.DeepEqual(plan.Update.Conflicts, conflicts) {
		t.Fatalf("update repair = %+v, %v", plan, err)
	}
	repair := plan.Update.RepairID
	edit := m.f.run("--json", "issue", "update", repair, "--title", "Unauthorised replacement", "--actor", "agent:builder", "--idempotency-key", "change-repair")
	if edit.err == nil {
		t.Fatal("ordinary issue edit changed the repair")
	}
	assertPreApprovalPermission(t, m.f, m.epic, m.request.Target.RunID, "current")
	if again, err := mergework.PlanEpicUpdate(ctx, m.options, m.epic, m.request.Target.RunID, mergework.UpdateRequest{}, m.runner(t)); err != nil || again.State != "busy" {
		t.Fatalf("second repair was not refused: %+v, %v", again, err)
	}
	hold := claimReportTask(t, m.f, m.epic, repair)
	lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-start"), "task.start")
	identityGit(t, m.f.workspace, "checkout", "--detach", base)
	// The two pinned parents include the original epic work and green main.
	var head, tree, resolution string
	if semantic {
		runGitForTest(t, m.f.workspace, "merge", "--no-ff", "--no-commit", main)
		automatic := strings.TrimSpace(identityGit(t, m.f.workspace, "write-tree"))
		if automatic != plan.Update.Tree || automatic == strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", base+"^{tree}")) {
			t.Fatalf("clean merge did not incorporate main's duplicate: %s", automatic)
		}
		identityGit(t, m.f.workspace, "rm", "-f", "duplicate.go")
		runGitForTest(t, m.f.workspace, "commit", "-qm", "Remove duplicate helper while merging main")
		head = strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
		tree = strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD^{tree}"))
		resolution = "Removed the duplicate helper from main, keeping the epic implementation."
	} else if unedited {
		runGitForTest(t, m.f.workspace, "merge", "--no-ff", "--no-edit", main)
		head = strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
		tree = strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD^{tree}"))
		if tree != plan.Update.Tree {
			t.Fatal("the retry should preserve Git's automatic merge tree")
		}
		resolution = "The confirmed failure did not recur on the retry; the automatic merge needed no edit."
	} else {
		// Construct the resolved conflict locally, preserving both parents.
		resolution = "Combined both changes in work.go."
		switch {
		case takeMain:
			identityGit(t, m.f.workspace, "checkout", main, "--", "work.go")
			resolution = "Resolved work.go by keeping the main side."
		case takeEpic:
			resolution = "Resolved work.go by keeping the epic side."
		default:
			writeBackupTestFile(t, filepath.Join(m.f.workspace, "work.go"), "combined epic and main work\n")
		}
		identityGit(t, m.f.workspace, "add", "work.go")
		tree = strings.TrimSpace(identityGit(t, m.f.workspace, "write-tree"))
		parents := []string{base, main}
		if scenario == "missing-pin-in-head" {
			parents = []string{base}
		}
		head = practiceHistoryCommit(t, m, tree, "Resolve work.go", parents...)
		identityGit(t, m.f.workspace, "reset", "--hard", head)
	}
	if neutral && tree != strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", base+"^{tree}")) {
		t.Fatal("resolution should preserve the epic's entire tree")
	}
	if binaryConflict && plan.Update.Tree != tree {
		t.Fatal("binary conflict should have no automatic-tree delta")
	}
	pr := &github.PullRequest{Number: 64, URL: "https://github.com/example/practice/pull/64", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: m.request.Target.Branch, Body: resolution + "\n\n## Rollback\nRevert the update."}
	m.facts = doneeval.GitHubFacts{PR: pr}
	prunable := plan.Update.Tree
	if binaryConflict {
		prunable = "" // the recorded tree is reachable from both the base and the head
	}
	if neutral {
		assertNeutralRepairChecks(t, m, hold, repair, marker, pr.URL, prunable, path)
	}
	wantChecks := []any{"unit"}
	if pathChecks {
		wantChecks = []any{"repair-path", "unit"}
	}
	if mixed {
		wantChecks = []any{"incoming-path", "repair-path", "unit"}
	}
	checked, _ := lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-check"), "check.execute")
	if len(checked["checks"].([]any)) != len(wantChecks) {
		t.Fatalf("repair did not run the required checks: %v", checked)
	}
	if neutral {
		pruneRepairTree(t, m.f.workspace, prunable)
	}
	h, _ := lifecycleResult(t, runEpicTargetHandoff(t, m.f, doneRunner(t, m.facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-handoff", "--pr", pr.URL), "task.handoff")
	if !reflect.DeepEqual(h["required_checks"], wantChecks) {
		t.Fatalf("repair hand-off did not require the edited path's check: %v", h)
	}
	reviewRoot := gittest.AddWorktree(t, m.f.workspace)
	identityGit(t, reviewRoot, "checkout", "--detach", head)
	claim := func(actor, kind, stream string) {
		t.Helper()
		review, _ := lifecycleResult(t, executeCommandForTest(reviewRoot, "--json", "next", "--claim", "--epic", m.epic, "--actor", actor, "--model", "claude/opus-5.5"), "next.claim")
		if review["kind"] != kind || review["hold"] == nil || review["task"].(map[string]any)["id"] != repair || review["review"].(map[string]any)["stream"] != stream {
			t.Fatalf("repair did not enter the run's %s queue: %v", stream, review)
		}
		if pathChecks && kind == "review" && !reflect.DeepEqual(review["review"].(map[string]any)["required_profiles"], []any{"code", "test-adequacy"}) {
			t.Fatalf("repair %s claim omits test adequacy: %v", stream, review)
		}
	}
	claim("agent:reviewer", "review", "primary")
	m.options.TaskID = repair
	m.request.Head, m.request.Base, m.request.PR, m.request.HandoffID = head, base, pr.URL, h["handoff_id"].(string)
	m.tree = tree
	m.remote = m.greenResponses(t)
	m.greenDefault(t, main)
	m.remote["pr"].(map[string]any)["body"] = pr.Body
	_, err = mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t))
	if scenario != "missing-pin-in-head" && (err == nil || !strings.Contains(err.Error(), "primary review")) {
		t.Fatalf("repair without reviews: %v", err)
	}
	if pathChecks {
		assertNeutralRepairReviewRefused(t, m, repair, "primary")
	}
	lifecycleResult(t, recordReviewTask(t, m.f, reviewInput(), "repair-primary", "agent:reviewer", repair), "review.record")
	_, err = mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t))
	if scenario != "missing-pin-in-head" && (err == nil || !strings.Contains(err.Error(), "separate review")) {
		t.Fatalf("repair without separate review: %v", err)
	}
	claim("agent:reviewer", "review", "separate")
	if pathChecks {
		assertNeutralRepairReviewRefused(t, m, repair, "separate")
	}
	in := reviewInput()
	in["stream"] = "separate"
	in["reviewer"].(map[string]any)["session_id"] = "repair-separate"
	lifecycleResult(t, recordReviewTask(t, m.f, in, "repair-separate", "agent:reviewer", repair), "review.record")
	_, err = mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t))
	if scenario != "missing-pin-in-head" && (err == nil || !strings.Contains(err.Error(), "judge's MERGE")) {
		t.Fatalf("repair without judge: %v", err)
	}
	claim("agent:sol-judge", "judge", "judge")
	in = judgeInput("MERGE")
	delete(in, "lane_raise")
	in["reviewer"].(map[string]any)["session_id"] = "repair-judge"
	lifecycleResult(t, recordReviewTask(t, m.f, in, "repair-judge", "agent:sol-judge", repair), "review.record")
	if scenario == "missing-pin-in-head" || scenario == "missing-pin-on-main" {
		if scenario == "missing-pin-on-main" {
			// Current main still descends from the original run base,
			// but its green tip no longer contains the recorded pin.
			rewritten := practiceHistoryCommit(t, m, mainBase+"^{tree}", "Rewritten main", mainBase)
			setHistoricalMain(t, m, rewritten)
		}
		before := startEventCount(t, m.f.workspace)
		// The repair is checked and has all three approving rounds.
		// The real record command must refuse before writing an attempt.
		recorded := runEpicLoopCommand(m, newEpicMergeRecordCommand(m.runner(t)), repair, "--actor", "agent:loop",
			"--handoff", m.request.HandoffID, "--head", head, "--base", base, "--pr", pr.URL,
			"--run-id", m.request.Target.RunID, "--branch", m.request.Target.Branch)
		if recorded.err == nil || !strings.Contains(recorded.stderr, "repair must include the pinned main commit") || startEventCount(t, m.f.workspace) != before {
			t.Fatalf("repair lacking pinned main was not refused before an attempt: %+v", recorded)
		}
		return
	}
	// Main can advance while the repair is being reviewed. Both the
	// current main and the pin used in the repair must still have green CI.
	identityGit(t, m.f.workspace, "checkout", "--detach", main)
	advanced := reportCommit(t, m.f, "independent-main.md")
	if takeMain {
		writeBackupTestFile(t, filepath.Join(m.f.workspace, "work.go"), "another main edit\n")
		identityGit(t, m.f.workspace, "add", "work.go")
		runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "More independent main work")
		identityGit(t, m.f.workspace, "checkout", main, "--", "work.go")
		runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Restore main's own pinned version")
		advanced = strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	}
	identityGit(t, m.f.workspace, "checkout", "--detach", head)
	setHistoricalMain(t, m, advanced)
	sourcePath := "actions/runs?head_sha=" + main + "&per_page=100&page=1&branch=trunk&event=push"
	sourceCI := m.remote[sourcePath].(map[string]any)["runs"].([]github.WorkflowRun)
	sourceCI[0].Conclusion = "failure"
	if _, err := mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t)); err == nil {
		t.Fatal("red pinned main was allowed into the repair")
	}
	sourceCI[0].Conclusion = "success"
	if neutral {
		assertRepairCurrentPathCheck(t, m, advanced, path)
	}
	permit := m.permit(t)
	if permit.Default.Commit != advanced || len(permit.UpdateCI) != 1 || permit.UpdateCI[0].HeadSHA != main {
		t.Fatalf("repair lost exact source CI: %+v", permit)
	}
	if permit.Update == nil || permit.Update.RepairID != repair || len(permit.ReviewIDs) != 3 || len(permit.CheckIDs) == 0 {
		t.Fatalf("repair permit = %+v", permit)
	}
	if len(permit.CheckIDs) != len(wantChecks) {
		t.Fatalf("repair permit omits the path-specific check: %+v", permit)
	}
	if semantic && !reflect.DeepEqual(permit.RepairPaths, []string{"duplicate.go"}) {
		t.Fatalf("semantic repair did not bind the edited path: %+v", permit.RepairPaths)
	}
	if unedited && len(permit.RepairPaths) != 0 {
		t.Fatalf("unedited repair recorded spurious edited paths: %+v", permit.RepairPaths)
	}
	if mixed {
		assertRepairMergePathAdmission(t, m, permit)
	}
	if neutral {
		const algorithm = "epic-repair-commits-v1"
		want := fmt.Sprintf("%x", sha256.Sum256([]byte(algorithm+"\n"+base+"\n"+main+"\n"+head+"\n")))
		if permit.Binding.Algorithm != algorithm || permit.Binding.Fingerprint != want || permit.Binding.Base != base || permit.Binding.Head != head {
			t.Fatalf("tree-neutral repair failed to bind its exact commits: %+v", permit.Binding)
		}
	}
	var replayed string
	refuseReplay := func() {
		t.Helper()
		setHistoricalMain(t, m, replayed)
		if err := mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t)); err == nil || !strings.Contains(err.Error(), repair) {
			t.Fatalf("main was allowed to contain the repair resolution before landing: %v", err)
		}
	}
	if scenario == "combined" {
		identityGit(t, m.f.workspace, "checkout", "--detach", advanced)
		identityGit(t, m.f.workspace, "checkout", head, "--", "work.go")
		runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Replay only the repair resolution")
		replayed = strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
		refuseReplay()
		setHistoricalMain(t, m, advanced)
		identityGit(t, m.f.workspace, "checkout", "--detach", head)
	}
	merged := recordEpicHistoryMerge(t, m)
	if err := mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t)); err != nil {
		t.Fatalf("account the repaired update: %v", err)
	}
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild repair: %#v", rebuilt)
	}
	report := m.f.run("epic", "report", m.epic)
	if report.err != nil || !strings.Contains(strings.Join(strings.Fields(report.stdout), " "), resolution) || !strings.Contains(report.stdout, "reviewed update repair") || !strings.Contains(report.stdout, merged[:8]) {
		t.Fatalf("report did not preserve repair: %#v", report)
	}
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", m.epic), "issue.show")
	if len(shown["plan"].([]any)) != 2 || len(shown["children"].([]any)) != 2 {
		t.Fatalf("repair changed the plan: %v", shown)
	}
	binding := epicrecord.LandingBinding{EpicID: m.epic, RunID: m.request.Target.RunID, ApprovalID: m.request.Target.RunID, Head: merged, Base: advanced, Tree: m.tree}
	reused := landingReviewInput(epicreview.Primary, "agent:reviewer", "repair-separate")
	if err := dryRunLandingSession(t, m.f, binding, reused); err == nil || !strings.Contains(err.Error(), repair) {
		t.Fatalf("repair reviewer could review the whole epic in the same session: %v", err)
	}
	next, _ := lifecycleResult(t, m.f.run("--json", "next", "--epic", m.epic), "next.get")
	if next["task"].(map[string]any)["id"] != nextTask {
		t.Fatalf("repair did not release next planned task: %v", next)
	}
	imported := assertUpdateRecovery(t, m)
	if scenario == "combined" {
		assertRepairCreationReplay(t, imported, repair)
	}
	if mixed || binaryConflict {
		assertRepairHandoffReplay(t, imported, repair, binaryConflict)
	}
	if scenario == "combined" {
		refuseReplay()
	}
}

func assertUpdateRecovery(t *testing.T, m *epicPermitFixture) string {
	t.Helper()
	before, _ := lifecycleResult(t, m.f.run("--json", "epic", "report", m.epic), "epic.report")
	archive := filepath.Join(t.TempDir(), "updates.zip")
	lifecycleResult(t, m.f.run("--json", "export", "create", archive), "export.create")
	imported := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported, "--json", "export", "import", archive, "--repository", imported, "--idempotency-key", "update-import"), "export.import")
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
		after, _ := lifecycleResult(t, executeCommandForTest(root, "--json", "epic", "report", m.epic), "epic.report")
		// The Git objects and remote tracking refs are not part of a
		// ledger archive. Update receipts themselves are offline facts.
		if !reflect.DeepEqual(updateReportFacts(before), updateReportFacts(after)) || len(updateReportFacts(after)) == 0 {
			t.Fatalf("portable recovery changed update receipts: %v", after)
		}
	}
	return imported
}

func updateReportFacts(report map[string]any) []string {
	var facts []string
	for _, raw := range report["sections"].([]any) {
		for _, fact := range raw.(map[string]any)["facts"].([]any) {
			text := fact.(map[string]any)["text"].(string)
			if strings.Contains(text, "clean update (Git's merge tree)") || strings.Contains(text, "reviewed update repair") ||
				strings.Contains(text, "run repair · main") || strings.Contains(text, "repair paths:") || strings.Contains(text, "update review receipts") || strings.Contains(text, "landing fix") {
				facts = append(facts, text)
			}
		}
	}
	return facts
}

func TestPreApprovalRehearsalEarlyUpdateOnlyWhenNeeded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	m, second := epicMergePair(t)
	start := m.request.Base
	base := recordEpicHistoryMerge(t, m)
	identityGit(t, m.f.workspace, "checkout", "--detach", start)
	main := reportCommit(t, m.f, "independent.md")
	setHistoricalMain(t, m, main)
	before := startEventCount(t, m.f.workspace)
	plan := func(request mergework.UpdateRequest) (mergework.UpdatePlan, error) {
		return mergework.PlanEpicUpdate(ctx, m.options, m.epic, m.request.Target.RunID, request, m.runner(t))
	}
	got, err := plan(mergework.UpdateRequest{})
	if err != nil || got.State != "not-due" || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("independent advance before last task was not deferred: %+v, %v", got, err)
	}
	args := []string{m.epic, m.request.Target.RunID, "--actor", "agent:loop", "--early", "The next task needs main"}
	preview, _ := lifecycleResult(t, runEpicLoopCommand(m, newEpicUpdateCommand(m.runner(t)), args...), "merge.epic-update")
	if preview["state"] != "clean" || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("explicit early update was refused or mutated the ledger: %v", preview)
	}
	// A semantic repair request is meaningful only for the tips inspected.
	stale := mergework.UpdateRequest{Early: "Renumber independently added migrations", Repair: true, Base: base, Main: start}
	if _, err := plan(stale); err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("stale repair proposal created work: %v", err)
	}
	stale.Main = main
	got, err = plan(stale)
	if err != nil || got.State != "repair" || got.Update.RepairID == "" || len(got.Update.Conflicts) != 0 {
		t.Fatalf("clean tree requiring edits did not create a repair: %+v, %v", got, err)
	}
	repair := got.Update.RepairID
	next, _ := lifecycleResult(t, m.f.run("--json", "next", "--epic", m.epic), "next.get")
	if next["task"].(map[string]any)["id"] != repair {
		t.Fatalf("next task overtook repair %s: %v", repair, next)
	}
	for _, raw := range next["queue"].([]any) {
		row := raw.(map[string]any)
		if row["id"] == second && row["reason"] == nil {
			t.Fatalf("ordinary task %s is ready while the repair is active", second)
		}
	}
	hold := claimReportTask(t, m.f, m.epic, repair)
	lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-start"), "task.start")
	identityGit(t, m.f.workspace, "checkout", "--detach", base)
	runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "merge", "--no-ff", "--no-edit", main)
	head := reportCommit(t, m.f, "protected/unsafe.md")
	pr := &github.PullRequest{Number: 64, URL: "https://github.com/example/practice/pull/64", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: m.request.Target.Branch, Body: "## Rollback\nRevert."}
	m.facts = doneeval.GitHubFacts{PR: pr}
	lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-check"), "check.execute")
	h, _ := lifecycleResult(t, runEpicTargetHandoff(t, m.f, doneRunner(t, m.facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "repair-handoff", "--pr", pr.URL), "task.handoff")
	m.options.TaskID = repair
	m.request.Head, m.request.Base, m.request.PR, m.request.HandoffID = head, base, pr.URL, h["handoff_id"].(string)
	before = startEventCount(t, m.f.workspace)
	_, err = mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t))
	if err == nil || !strings.Contains(err.Error(), "protected/unsafe.md") || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("protected repair edit was not refused: %v", err)
	}
}

func TestPreApprovalRehearsalEarlyCleanUpdateObservation(t *testing.T) {
	t.Parallel()
	for _, mismatch := range []bool{false, true} {
		t.Run(fmt.Sprint(mismatch), func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			configureEpicTargetMerge(t, f)
			approved := approveWithdrawalTestRun(t, f, epic)
			base := approved["base"].(map[string]any)["commit"].(string)
			branch := "epic/" + epic
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/"+branch, base)
			main := reportCommit(t, f, "independent.md")
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", main)
			tree := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", main+"^{tree}"))
			m := &epicPermitFixture{f: f, epic: epic, task: task, tree: tree, options: mergework.Options{
				WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, Actor: "agent:loop", TaskID: epic, Clock: f.clock,
			}}
			head := practiceHistoryCommit(t, m, tree, "Clean update before first task", base, main)
			pr := &github.PullRequest{Number: 64, URL: "https://github.com/example/practice/pull/64", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: branch}
			m.facts = doneeval.GitHubFacts{PR: pr}
			m.request = mergework.EpicMergeRequest{PR: pr.URL, Head: head, Base: base, Target: epicrecord.TaskTarget{RunID: approved["id"].(string), Branch: branch}}
			m.remote = m.greenResponses(t)
			m.greenDefault(t, main)
			attempt, err := mergework.RecordCleanEpicUpdate(t.Context(), m.options, m.request, "The first task needs main", m.runner(t))
			if err != nil {
				t.Fatal(err)
			}
			next, _ := lifecycleResult(t, f.run("--json", "next", "--epic", epic), "next.get")
			if next["kind"] != "none" {
				t.Fatalf("task overtook the pending update: %v", next)
			}
			mergedTree := tree
			if mismatch {
				withdrawTestRun(t, f, epic)
				status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
				if status["epic_run"] != nil || len(status["epic_updates"].([]any)) != 1 {
					t.Fatalf("withdrawal lost pending update: %v", status)
				}
				mergedTree = strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", base+"^{tree}"))
			}
			merged := practiceHistoryCommit(t, m, mergedTree, "Merge update PR", base, head)
			m.mergedResponse(attempt)
			m.remote["pr"].(map[string]any)["mergeCommit"] = map[string]any{"oid": merged}
			m.remote["git/commits/"+merged] = map[string]any{"sha": merged, "tree": mergedTree, "parents": []string{base, head}}
			m.remote["git/ref/heads/"+url.PathEscape(branch)] = practiceBranchRef(branch, merged)
			observed, err := mergework.ObserveEpicMerge(t.Context(), m.options, attempt.ID, m.runner(t))
			if mismatch {
				if err == nil || observed.InEpic || observed.ID == "" {
					t.Fatalf("mismatched update counted: %+v, %v", observed, err)
				}
				return
			}
			if err != nil || !observed.InEpic {
				t.Fatalf("clean update refused: %+v, %v", observed, err)
			}
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/"+branch, merged)
			if err := mergework.VerifyEpicRunBranches(t.Context(), m.options, epic, m.request.Target.RunID, m.runner(t)); err != nil {
				t.Fatalf("main's own change was mistaken for epic work: %v", err)
			}
			next, _ = lifecycleResult(t, f.run("--json", "next", "--epic", epic), "next.get")
			if next["task"].(map[string]any)["id"] != task {
				t.Fatalf("first task did not follow update: %v", next)
			}
			setHistoricalMain(t, m, base)
			if err := mergework.VerifyEpicRunBranches(t.Context(), m.options, epic, m.request.Target.RunID, m.runner(t)); err == nil || !strings.Contains(err.Error(), "no longer includes recorded update source") {
				t.Fatalf("rewritten main lost its recorded update source: %v", err)
			}
		})
	}
}
