//go:build fid_epic_rehearsal

package main

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalUnaccountedEpicHistory(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"direct commit", "GitHub merge"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			m, task := epicMergePair(t)
			// No merge attempt was recorded. The next task is built against
			// the unauthorized tip and has otherwise qualifying evidence.
			tip := m.request.Head
			if scenario == "GitHub merge" {
				tip = practiceHistoryCommit(t, m, m.tree, "Merge on GitHub by hand", m.request.Base, m.request.Head)
				pr := m.remote["pr"].(map[string]any)
				pr["state"], pr["mergedAt"], pr["mergeCommit"] = "MERGED", "2026-12-30T10:00:00Z", map[string]any{"oid": tip}
				m.remote["git/commits/"+tip] = map[string]any{"sha": tip, "tree": m.tree, "parents": []string{m.request.Base, m.request.Head}}
			}
			identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/"+m.request.Target.Branch, tip)
			m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, tip)
			assertEpicMergeRefusal(t, mergework.VerifyEpicRunBranches(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t)), tip)
			second := secondEpicMergeFixture(t, m, task, tip, true)
			before := startEventCount(t, second.f.workspace)
			_, err := mergework.PrepareEpicMerge(context.Background(), second.options, second.request, second.runner(t))
			if err == nil || !strings.Contains(err.Error(), tip) || !strings.Contains(err.Error(), "unaccounted") || startEventCount(t, second.f.workspace) != before {
				t.Fatalf("unrecorded %s must stop permission at %s: %v", scenario, tip, err)
			}
		})
	}
}

func TestPreApprovalRehearsalEpicHistoryEarlyMain(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	permit := m.permit(t)
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", m.request.Head)
	m.greenDefault(t, m.request.Head)
	m.refuseRecheck(t, permit, m.request.Head)
}

func TestPreApprovalRehearsalEpicHistorySecondParentOnMain(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	permit := m.permit(t)
	// The new merge's first-parent delta is empty (an ours merge), so the
	// task is discoverable only through the second parent's commit history.
	independent := practiceHistoryCommit(t, m, m.request.Base+"^{tree}", "Independent advance", m.request.Base)
	merged := practiceHistoryCommit(t, m, independent+"^{tree}", "Merge task on main", independent, m.request.Head)
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", merged)
	m.greenDefault(t, merged)
	before := startEventCount(t, m.f.workspace)
	err := mergework.VerifyEpicRunBranches(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t))
	if err == nil || !strings.Contains(err.Error(), m.task) || !strings.Contains(err.Error(), m.request.Head) {
		t.Fatalf("task %s reached main through second parent %s: %v", m.task, m.request.Head, err)
	}
	m.refuseRecheck(t, permit, m.request.Head)
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("second-parent observation changed the ledger")
	}
}

func TestPreApprovalRehearsalEpicHistoryRetargetedMerge(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	permit := m.permit(t)
	// A squash merge on main does not contain the task's exact head.
	merged := practiceHistoryCommit(t, m, m.tree, "Squash retargeted PR", m.request.Base)
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", merged)
	m.greenDefault(t, merged)
	pr := m.remote["pr"].(map[string]any)
	pr["state"], pr["baseRefName"], pr["baseRefOid"] = "MERGED", "trunk", merged
	pr["mergedAt"], pr["mergeCommit"] = "2026-12-30T10:00:00Z", map[string]any{"oid": merged}
	m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, m.request.Base)
	m.refuseRecheck(t, permit, merged)
}

func TestPreApprovalRehearsalEpicHistoryTrackingTipChangesDuringObservation(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	ctx := context.Background()
	green := m.runner(t)
	independent := practiceHistoryCommit(t, m, m.request.Base+"^{tree}", "Independent advance", m.request.Base)
	before := startEventCount(t, m.f.workspace)
	verify := func(runner github.Runner) error {
		return mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, runner)
	}
	if err := verify(green); err != nil {
		t.Fatalf("initial history refused: %v", err)
	}
	moved := false
	err := verify(func(ctx context.Context, args, env []string) github.Result {
		if !moved {
			moved = true
			identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
		}
		// GitHub still reports the originally fetched tip. Both local
		// snapshots are independently valid, but they are different.
		return green(ctx, args, env)
	})
	if !moved || err == nil || !strings.Contains(err.Error(), "history changed during GitHub observation") {
		t.Fatalf("changed tracking tip %s escaped the final snapshot check: %v", independent, err)
	}
	m.greenDefault(t, independent)
	if err := verify(m.runner(t)); err != nil {
		t.Fatalf("new history refused after remote tip matches: %v", err)
	}
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("history comparison changed the ledger")
	}
}

func TestPreApprovalRehearsalEpicHistoryCheckedHeadOnMain(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	path := filepath.Join(f.workspace, ".fid.toml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeBackupTestFile(t, path, strings.ReplaceAll(string(raw), "checks = []", "checks = ['unit']")+"\n[checks.unit]\nrun = ['true']\ntimeout = '1m'\n")
	configureEpicTargetMerge(t, f)
	run := approveWithdrawalTestRun(t, f, epic)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "work.md")
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", head)
	o := mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, Actor: "agent:loop"}
	before := startEventCount(t, f.workspace)
	err = mergework.VerifyEpicRunBranches(context.Background(), o, epic, run["id"].(string), func(context.Context, []string, []string) github.Result {
		t.Fatal("unaccounted checked head contacted GitHub")
		return github.Result{}
	})
	if err == nil || !strings.Contains(err.Error(), "checked commit") || !strings.Contains(err.Error(), head) || !strings.Contains(err.Error(), task) || startEventCount(t, f.workspace) != before {
		t.Fatalf("checked task commit reached main before hand-off: %v", err)
	}
}

func TestPreApprovalRehearsalEpicHistoryWholeRun(t *testing.T) {
	t.Parallel()
	m, task := epicMergePair(t)
	ctx := context.Background()
	verify := func() error {
		return mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t))
	}
	before := startEventCount(t, m.f.workspace)
	if err := verify(); err != nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("initial run branch was refused or history was changed: %v", err)
	}
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	assertEpicMergeRefusal(t, verify(), attempt.ID)
	merged := practiceHistoryCommit(t, m, m.tree, "Merge accounted task", m.request.Base, m.request.Head)
	m.mergedResponse(attempt)
	m.remote["pr"].(map[string]any)["mergeCommit"] = map[string]any{"oid": merged}
	m.remote["git/commits/"+merged] = map[string]any{"sha": merged, "tree": m.tree, "parents": []string{m.request.Base, m.request.Head}}
	ref := "refs/remotes/origin/" + m.request.Target.Branch
	remoteRef := "git/ref/heads/" + url.PathEscape(m.request.Target.Branch)
	m.remote[remoteRef] = practiceBranchRef(m.request.Target.Branch, merged)
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic {
		t.Fatalf("accounted merge was refused: %+v, %v", observed, err)
	}
	// The remote merge is already recorded but the local tracking branch
	// hasn't been fetched. Refuse until the same merge is available locally.
	assertEpicMergeRefusal(t, verify(), merged)
	identityGit(t, m.f.workspace, "update-ref", ref, merged)
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	before = startEventCount(t, m.f.workspace)
	if err := verify(); err != nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("recorded merge failed history check after rebuild: %v", err)
	}
	// Independent main changes are permitted while the epic is being built.
	main := practiceHistoryCommit(t, m, m.request.Base+"^{tree}", "Independent main change", m.request.Base)
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", main)
	m.greenDefault(t, main)
	if err := verify(); err != nil {
		t.Fatalf("independent main advance was refused: %v", err)
	}
	// Renew the plan on the later main commit. The run must still account
	// for its branch from the original starting commit.
	addPlanCriterion(t, m.f, task, "Confirmed revised requirement", 1)
	reapproved := runPreApproval(m.f, preApprovalRunner(t, m.f, "success"), "human:mark", m.epic, "yes current\n"+m.epic+"\n", true, true)
	if reapproved.err != nil {
		t.Fatalf("re-approval: %#v", reapproved)
	}
	if err := verify(); err != nil {
		t.Fatalf("re-approval lost original branch accounting: %v", err)
	}
	before = startEventCount(t, m.f.workspace)
	// Two unaccounted commits follow the verified merge. The remote tip is
	// first observed before fetch, then history must identify the earlier one.
	rogue := practiceHistoryCommit(t, m, m.tree, "Direct push", merged)
	tip := practiceHistoryCommit(t, m, m.tree, "Second direct push", rogue)
	m.remote[remoteRef] = practiceBranchRef(m.request.Target.Branch, tip)
	assertEpicMergeRefusal(t, verify(), tip)
	identityGit(t, m.f.workspace, "update-ref", ref, tip)
	assertEpicMergeRefusal(t, verify(), rogue)
	// Even a verified, correctly recorded epic merge may not reach main early.
	identityGit(t, m.f.workspace, "update-ref", ref, merged)
	m.remote[remoteRef] = practiceBranchRef(m.request.Target.Branch, merged)
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", merged)
	m.greenDefault(t, merged)
	assertEpicMergeRefusal(t, verify(), merged)
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("history observations changed the ledger")
	}
}

func TestPreApprovalRehearsalEpicHistoryOtherTaskPR(t *testing.T) {
	t.Parallel()
	first, task := epicMergePair(t)
	second := secondEpicMergeFixture(t, first, task, first.request.Base, true)
	permit := second.permit(t)
	merged := practiceHistoryCommit(t, first, first.tree, "Squash first task on main", first.request.Base)
	pr := first.remote["pr"].(map[string]any)
	pr["state"], pr["baseRefName"], pr["baseRefOid"] = "MERGED", "trunk", merged
	pr["mergedAt"], pr["mergeCommit"] = "2026-12-30T10:00:00Z", map[string]any{"oid": merged}
	// Local refs still describe the earlier observation. The other task's
	// PR alone must be sufficient to stop a new merge from being sent.
	second.refuseRecheck(t, permit, merged)
}

func TestPreApprovalRehearsalEpicHistoryOtherTaskOpenPRRetargeted(t *testing.T) {
	t.Parallel()
	first, task := epicMergePair(t)
	second := secondEpicMergeFixture(t, first, task, first.request.Base, true)
	permit := second.permit(t)
	ctx := context.Background()
	before := startEventCount(t, second.f.workspace)
	// The first task's PR is still open and the tips stay fixed. Only
	// its target changes after the second task obtained permission.
	// A PR handed off in this run must target the epic branch exclusively.
	for _, branch := range []string{"trunk", "unrelated"} {
		first.remote["pr"].(map[string]any)["baseRefName"] = branch
		assertRetargeted := func(err error) {
			t.Helper()
			if err == nil || !strings.Contains(err.Error(), first.task) || !strings.Contains(err.Error(), first.request.PR) || !strings.Contains(err.Error(), "base-branch mismatch") || !strings.Contains(err.Error(), "got "+branch) {
				t.Errorf("retargeted open PR %s for task %s escaped detection: %v", first.request.PR, first.task, err)
			}
		}
		assertRetargeted(mergework.VerifyEpicRunBranches(ctx, second.options, second.epic, second.request.Target.RunID, second.runner(t)))
		attempt, err := mergework.RecordEpicMergeAttempt(ctx, second.options, permit, second.runner(t))
		assertRetargeted(err)
		if attempt.ID != "" || startEventCount(t, second.f.workspace) != before {
			t.Fatalf("retargeted open PR allowed attempt %s to be written", attempt.ID)
		}
	}
}

func TestPreApprovalRehearsalEpicHistoryRetargetedAfterAttempt(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	m.mergedResponse(attempt)
	// GitHub reports the exact head and tree but the PR was pointed at
	// main after permission was recorded. Its merge is never counted.
	m.remote["pr"].(map[string]any)["baseRefName"] = "trunk"
	m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, m.request.Base)
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err == nil || observed.InEpic || observed.Commit.SHA != practiceMergedCommit || !strings.Contains(err.Error(), practiceMergedCommit) {
		t.Fatalf("retargeted merge was counted or lost: %+v, %v", observed, err)
	}
	assertEpicMergeRefusal(t, mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t)), practiceMergedCommit)
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	assertEpicMergeRefusal(t, mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t)), practiceMergedCommit)
}

func practiceHistoryCommit(t *testing.T, m *epicPermitFixture, tree, message string, parents ...string) string {
	t.Helper()
	args := []string{"-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false", "commit-tree", tree, "-m", message}
	for _, parent := range parents {
		args = append(args, "-p", parent)
	}
	return strings.TrimSpace(identityGit(t, m.f.workspace, args...))
}

func TestPreApprovalRehearsalEpicHistoryPartOfTaskOnMain(t *testing.T) {
	t.Parallel()
	for _, empty := range []bool{false, true} {
		name := "nonempty commit"
		if empty {
			name = "empty commit"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			configureEpicTargetMerge(t, f)
			run := approveWithdrawalTestRun(t, f, epic)
			hold := reportStart(t, f, epic, task)
			var first string
			if empty {
				runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "Empty task commit")
				first = strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
			} else {
				first = reportCommit(t, f, "first.md")
			}
			head := reportCommit(t, f, "second.md")
			base := run["base"].(map[string]any)["commit"].(string)
			pr := &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: "epic/" + epic}
			lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
			lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, doneeval.GitHubFacts{PR: pr}, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", pr.URL), "task.handoff")
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", first)
			o := mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, Actor: "agent:loop"}
			before := startEventCount(t, f.workspace)
			err := mergework.VerifyEpicRunBranches(context.Background(), o, epic, run["id"].(string), func(context.Context, []string, []string) github.Result {
				t.Fatal("unaccounted task commit contacted GitHub")
				return github.Result{}
			})
			if err == nil || !strings.Contains(err.Error(), first) || !strings.Contains(err.Error(), task) || startEventCount(t, f.workspace) != before {
				t.Fatalf("partial task history on main escaped detection: %v", err)
			}
		})
	}
}

func TestPreApprovalRehearsalEpicHistoryRecordedTreeMismatch(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	// The stub's observation claims the reviewed tree, but the Git object
	// at its claimed SHA has a different tree. Fetching it exposes the mismatch.
	merged := practiceHistoryCommit(t, m, m.request.Base+"^{tree}", "Wrong tree", m.request.Base, m.request.Head)
	m.mergedResponse(attempt)
	m.remote["pr"].(map[string]any)["mergeCommit"] = map[string]any{"oid": merged}
	m.remote["git/commits/"+merged] = map[string]any{"sha": merged, "tree": m.tree, "parents": []string{m.request.Base, m.request.Head}}
	m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, merged)
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic {
		t.Fatalf("stubbed observation did not count: %+v, %v", observed, err)
	}
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/"+m.request.Target.Branch, merged)
	assertEpicMergeRefusal(t, mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t)), merged)
}

func TestPreApprovalRehearsalEpicHistoryRecordedParentMismatch(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	// The merge has the correct tree and first parent. Its second parent
	// contains the same tree as the task but has a different commit ID.
	other := practiceHistoryCommit(t, m, m.tree, "Different task head", m.request.Base)
	merged := practiceHistoryCommit(t, m, m.tree, "Wrong second parent", m.request.Base, other)
	m.mergedResponse(attempt)
	m.remote["pr"].(map[string]any)["mergeCommit"] = map[string]any{"oid": merged}
	m.remote["git/commits/"+merged] = map[string]any{"sha": merged, "tree": m.tree, "parents": []string{m.request.Base, m.request.Head}}
	m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, merged)
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic {
		t.Fatalf("stubbed observation did not count: %+v, %v", observed, err)
	}
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/"+m.request.Target.Branch, merged)
	before := startEventCount(t, m.f.workspace)
	err = mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t))
	if err == nil || !strings.Contains(err.Error(), "unaccounted parent history") || !strings.Contains(err.Error(), merged) {
		t.Fatalf("fetched merge %s with the wrong second parent escaped detection: %v", merged, err)
	}
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("parent mismatch changed the ledger")
	}
}

func TestPreApprovalRehearsalEpicHistoryAdmissionRejectsStaleBase(t *testing.T) {
	t.Parallel()
	first, task := epicMergePair(t)
	second := secondEpicMergeFixture(t, first, task, first.request.Base, true)
	// Both tasks initially have a valid permit against the original tip.
	// A later attempt for the second must not reuse that old base once the
	// first merge has been recorded, even during historical admission.
	stale := second.permit(t)
	assertSecondEpicMergeAdmission(t, second, stale, "")
	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, first.options, first.permit(t), first.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	first.mergedResponse(attempt)
	observed, err := mergework.ObserveEpicMerge(ctx, first.options, attempt.ID, first.runner(t))
	if err != nil || !observed.InEpic {
		t.Fatalf("first merge did not count: %+v, %v", observed, err)
	}
	assertSecondEpicMergeAdmission(t, second, stale, practiceMergedCommit)
}

func TestPreApprovalRehearsalEpicHistoryEarlierOrdinaryPR(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name                           string
		alreadyMerged, updated, edited bool
	}{
		{"merged before run", true, false, false},
		{"merged during run", false, false, false},
		{"PR with extra file merged before run", true, true, false},
		{"PR with extra file merged during run", false, true, false},
		{"updated PR merged before run", true, true, true},
		{"updated PR merged during run", false, true, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			configureEpicTargetMerge(t, f)
			approveTestEpic(t, f, epic)
			base := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/trunk"))
			hold := reportStart(t, f, epic, task)
			head := reportCommit(t, f, "ordinary.md")
			prURL := "https://github.com/example/practice/pull/63"
			lifecycleResult(t, f.run("--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "ordinary-handoff", "--pr", prURL), "task.handoff")
			m := &epicPermitFixture{f: f, epic: epic, task: task, facts: doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: prURL}},
				options: mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, Actor: "agent:loop"}}
			if scenario.updated {
				// The earlier PR gained another file after hand-off.
				head = reportCommit(t, f, "later.md")
			}
			if scenario.edited {
				// Edit the task's own line so replay matching cannot
				// detect the squash. The PR guard must work independently.
				writeBackupTestFile(t, filepath.Join(f.workspace, "ordinary.md"), "Edited task content\n")
				runGitForTest(t, f.workspace, "add", "ordinary.md")
				runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Edit handed-off work")
				head = strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
			}
			merged := practiceHistoryCommit(t, m, head+"^{tree}", "Squash ordinary PR", base)
			if scenario.alreadyMerged {
				identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", merged)
			}
			run := approveWithdrawalTestRun(t, f, epic)
			tip := merged
			if scenario.alreadyMerged {
				// New independent work must not be attributed to a task
				// whose change was already present when the run started.
				identityGit(t, f.workspace, "checkout", "--detach", merged)
				tip = reportCommit(t, f, "independent.md")
			}
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", tip)
			branch := "epic/" + epic
			m.request.Target = epicrecord.TaskTarget{RunID: run["id"].(string), Branch: branch}
			m.remote = map[string]any{
				"pr":                  map[string]any{"number": 63, "url": prURL, "state": "MERGED", "mergedAt": "2026-12-30T10:00:00Z", "mergeCommit": map[string]any{"oid": merged}, "headRefOid": head, "headRefName": "ordinary", "baseRefName": "trunk", "baseRefOid": merged, "isCrossRepository": false, "body": "Ordinary work"},
				"":                    map[string]any{"full_name": practiceRepo, "default_branch": "trunk"},
				"git/ref/heads/trunk": practiceBranchRef("trunk", tip),
				"git/ref/heads/" + url.PathEscape(branch): practiceBranchRef(branch, run["base"].(map[string]any)["commit"].(string)),
			}
			before := startEventCount(t, f.workspace)
			err := mergework.VerifyEpicRunBranches(context.Background(), m.options, epic, m.request.Target.RunID, m.runner(t))
			if scenario.alreadyMerged {
				if err != nil {
					t.Fatalf("ordinary merge predating run stopped it: %v", err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), merged) {
					t.Fatalf("ordinary task %s merged during the run as %s escaped detection: %v", task, merged, err)
				}
				if scenario.edited && (!strings.Contains(err.Error(), prURL) || !strings.Contains(err.Error(), "merged as unaccounted commit")) {
					t.Fatalf("updated ordinary PR %s merged during the run as %s escaped the PR guard: %v", prURL, merged, err)
				}
			}
			if startEventCount(t, f.workspace) != before {
				t.Fatal("earlier PR observation changed the ledger")
			}
		})
	}
}

func TestPreApprovalRehearsalEpicHistoryEarlierOpenPRRetargeted(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	policyPath := filepath.Join(f.workspace, ".fid.toml")
	policy, err := os.ReadFile(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	configured := strings.ReplaceAll(string(policy), "checks = []", "checks = ['unit']")
	configured = strings.Replace(configured, "test_adequacy = []", "test_adequacy = ['**/*.go']", 1)
	writeBackupTestFile(t, policyPath, configured+"\n[checks.unit]\nrun = ['true']\ntimeout = '1m'\ndefined_by = ['Makefile']\n")
	configureEpicTargetMerge(t, f)
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "Second work", "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "second-task"), "issue.create")
	secondTask := created["issue"].(map[string]any)["id"].(string)
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, "ordinary.md")
	prURL := "https://github.com/example/practice/pull/63"
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "ordinary-check"), "check.execute")
	lifecycleResult(t, f.run("--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "ordinary-handoff", "--pr", prURL), "task.handoff")
	run := approveWithdrawalTestRun(t, f, epic)
	base := run["base"].(map[string]any)["commit"].(string)
	branch := "epic/" + epic
	pr := map[string]any{"number": 63, "url": prURL, "state": "OPEN", "mergedAt": nil, "mergeCommit": nil, "headRefOid": head, "headRefName": "ordinary", "baseRefName": branch, "baseRefOid": base, "isCrossRepository": false, "body": "Ordinary work"}
	first := &epicPermitFixture{f: f, epic: epic, task: task,
		options: mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, Actor: "agent:loop", Clock: f.clock},
		request: mergework.EpicMergeRequest{PR: prURL, Head: head, Base: base, Target: epicrecord.TaskTarget{RunID: run["id"].(string), Branch: branch}},
		remote:  map[string]any{"pr": pr}}
	second := secondEpicMergeFixture(t, first, secondTask, base, true)
	ctx := context.Background()
	before := startEventCount(t, second.f.workspace)
	// Earlier open PRs on other branches and closed, unmerged PRs on
	// the default branch are allowed. Only the current run's open PRs
	// are required to target the epic.
	for _, allowed := range []struct{ state, branch string }{{"OPEN", "unrelated"}, {"CLOSED", "trunk"}, {"OPEN", branch}} {
		pr["state"], pr["baseRefName"] = allowed.state, allowed.branch
		if err := mergework.VerifyEpicRunBranches(ctx, second.options, epic, second.request.Target.RunID, second.runner(t)); err != nil {
			t.Fatalf("earlier %s PR against %s stopped the run: %v", allowed.state, allowed.branch, err)
		}
	}
	permit := second.permit(t)
	// The prior ordinary hand-off's PR is still open. Only its base changes
	// after the second task obtained permission; neither branch tip moves.
	pr["baseRefName"] = "trunk"
	assertRetargeted := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), prURL) || !strings.Contains(err.Error(), "base-branch mismatch") || !strings.Contains(err.Error(), "got trunk") {
			t.Errorf("earlier open PR %s for task %s escaped detection: %v", prURL, task, err)
		}
	}
	assertRetargeted(mergework.VerifyEpicRunBranches(ctx, second.options, epic, second.request.Target.RunID, second.runner(t)))
	_, err = mergework.PrepareEpicMerge(ctx, second.options, second.request, second.runner(t))
	assertRetargeted(err)
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, second.options, permit, second.runner(t))
	assertRetargeted(err)
	if attempt.ID != "" || startEventCount(t, second.f.workspace) != before {
		t.Fatalf("retargeted earlier PR allowed attempt %s to be written", attempt.ID)
	}
}
