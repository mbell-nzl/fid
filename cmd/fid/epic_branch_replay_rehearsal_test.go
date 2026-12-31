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
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalEpicHistoryCherryPick(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"with source trailer", "without source trailer", "with source trailer and additional change", "with source trailer and edited task change"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			ctx := context.Background()
			verify := func() error {
				return mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t))
			}
			identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
			independent := reportCommit(t, m.f, "independent.md")
			identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
			m.greenDefault(t, independent)
			before := startEventCount(t, m.f.workspace)
			if err := verify(); err != nil {
				t.Fatalf("independent main advance: %v", err)
			}
			permit := m.permit(t)
			// A distinct change to the same path is not a replay.
			writeBackupTestFile(t, filepath.Join(m.f.workspace, "work.go"), "Independent content\n")
			identityGit(t, m.f.workspace, "add", "work.go")
			runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Independent same-path change")
			distinct := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
			identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", distinct)
			m.greenDefault(t, distinct)
			if err := verify(); err != nil {
				t.Fatalf("different change to the same path: %v", err)
			}
			runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "revert", "--no-edit", distinct)
			args := []string{"-c", "commit.gpgsign=false", "cherry-pick"}
			if scenario != "without source trailer" {
				args = append(args, "-x")
			}
			runGitForTest(t, m.f.workspace, append(args, m.request.Head)...)
			switch scenario {
			case "with source trailer and additional change":
				writeBackupTestFile(t, filepath.Join(m.f.workspace, "extra.md"), "Also changed\n")
				identityGit(t, m.f.workspace, "add", "extra.md")
				runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "--amend", "--no-edit")
			case "with source trailer and edited task change":
				// The changed task line defeats replay matching itself.
				// The source marker must independently stop this cherry-pick.
				writeBackupTestFile(t, filepath.Join(m.f.workspace, "work.go"), "Edited task content\n")
				identityGit(t, m.f.workspace, "add", "work.go")
				runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "--amend", "--no-edit")
			}
			replayed := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
			if replayed == m.request.Head {
				t.Fatal("cherry-pick unexpectedly retained hand-off commit")
			}
			identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", replayed)
			m.greenDefault(t, replayed)
			// The known PR remains open against the epic. All three gates
			// must refuse the replay itself and identify the task and commit.
			assertReplayRefusal := func(err error) {
				t.Helper()
				if err == nil || !strings.Contains(err.Error(), m.task) || !strings.Contains(err.Error(), replayed) {
					t.Errorf("task %s replayed as %s escaped detection: %v", m.task, replayed, err)
				}
			}
			assertReplayRefusal(verify())
			fresh, err := mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t))
			assertReplayRefusal(err)
			if err == nil {
				permit = fresh
			}
			_, err = mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t))
			assertReplayRefusal(err)
			if startEventCount(t, m.f.workspace) != before {
				t.Fatal("replayed task wrote a merge attempt")
			}
		})
	}
}

func TestPreApprovalRehearsalEpicHistoryCherryPickAfterContextEdit(t *testing.T) {
	t.Parallel()
	testEpicHistoryCherryPickAfterMainEdit(t, func(f *statusFixture, original string) {
		writeBackupTestFile(t, filepath.Join(f.workspace, "work.go"), strings.Replace(original, "Original comment", "Updated comment", 1))
		runGitForTest(t, f.workspace, "add", "work.go")
	})
}

func TestPreApprovalRehearsalEpicHistoryCherryPickAfterRename(t *testing.T) {
	t.Parallel()
	testEpicHistoryCherryPickAfterMainEdit(t, func(f *statusFixture, _ string) {
		runGitForTest(t, f.workspace, "mv", "work.go", "renamed.go")
	})
}

func testEpicHistoryCherryPickAfterMainEdit(t *testing.T, edit func(*statusFixture, string)) {
	t.Helper()
	const original = "package practice\n\n// Original comment\n\nconst Value = 1\n"
	commitWork := func(f *statusFixture, contents, message string) string {
		writeBackupTestFile(t, filepath.Join(f.workspace, "work.go"), contents)
		runGitForTest(t, f.workspace, "add", "work.go")
		runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", message)
		return strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	}
	m := newEpicPermitFixtureWithWork(t, "human:mark", "assured", true, true, true, nil,
		func(f *statusFixture, _, _ string) {
			base := commitWork(f, original, "Initial value")
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
		}, func(f *statusFixture) string {
			return commitWork(f, strings.Replace(original, "Value = 1", "Value = 2", 1), "Change value")
		})
	ctx := context.Background()
	verify := func() error {
		return mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t))
	}
	identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
	edit(m.f, original)
	runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Independent default branch edit")
	independent := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
	m.greenDefault(t, independent)
	before := startEventCount(t, m.f.workspace)
	if err := verify(); err != nil {
		t.Fatalf("independent default branch edit was refused: %v", err)
	}
	permit := m.permit(t)
	runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "cherry-pick", m.request.Head)
	replayed := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	if replayed == m.request.Head {
		t.Fatal("cherry-pick unexpectedly retained hand-off commit")
	}
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", replayed)
	m.greenDefault(t, replayed)
	assertReplayRefusal := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), m.task) || !strings.Contains(err.Error(), replayed) {
			t.Errorf("task %s replayed after a default branch edit as %s escaped detection: %v", m.task, replayed, err)
		}
	}
	assertReplayRefusal(verify())
	fresh, err := mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t))
	assertReplayRefusal(err)
	if err == nil {
		permit = fresh
	}
	_, err = mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t))
	assertReplayRefusal(err)
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("replayed task wrote a merge attempt")
	}
}

func TestPreApprovalRehearsalEpicHistoryReplayedComparison(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"part of hand-off", "squashed hand-off", "checked head without hand-off", "first checked commit without hand-off", "squashed checked head without hand-off", "squashed net hand-off", "squashed net checked head without hand-off"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			f, epic, task := replayCheckFixture(t)
			run := approveWithdrawalTestRun(t, f, epic)
			hold := reportStart(t, f, epic, task)
			var first, head string
			if strings.Contains(scenario, "net") {
				// Neither single commit establishes the net change: the
				// first adds a temporary file, and the second only removes it.
				first = reportCommit(t, f, "first.md", "temporary.md")
				runGitForTest(t, f.workspace, "rm", "temporary.md")
				runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Remove temporary file")
				head = strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
			} else {
				first = reportCommit(t, f, "first.md")
				head = reportCommit(t, f, "second.md")
			}
			base := run["base"].(map[string]any)["commit"].(string)
			branch := "epic/" + epic
			pr := &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: branch}
			lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
			if !strings.HasSuffix(scenario, "without hand-off") {
				lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, doneeval.GitHubFacts{PR: pr}, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", pr.URL), "task.handoff")
			}
			identityGit(t, f.workspace, "checkout", "--detach", base)
			reportCommit(t, f, "independent.md")
			switch scenario {
			case "part of hand-off", "first checked commit without hand-off":
				runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "cherry-pick", first)
			case "squashed hand-off", "squashed checked head without hand-off", "squashed net hand-off", "squashed net checked head without hand-off":
				runGitForTest(t, f.workspace, "merge", "--squash", head)
				runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Manual squash")
			case "checked head without hand-off":
				runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "cherry-pick", head)
			}
			replayed := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
			if replayed == first || replayed == head {
				t.Fatal("replay retained a task commit ID")
			}
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", replayed)
			o := mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, Actor: "agent:loop"}
			before := startEventCount(t, f.workspace)
			m := &epicPermitFixture{f: f, facts: doneeval.GitHubFacts{PR: pr}, tree: strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", head+"^{tree}"))}
			m.remote = m.greenResponses(t)
			m.greenDefault(t, replayed)
			err := mergework.VerifyEpicRunBranches(context.Background(), o, epic, run["id"].(string), m.runner(t))
			if err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), replayed) {
				t.Fatalf("task %s replayed as %s escaped detection: %v", task, replayed, err)
			}
			if startEventCount(t, f.workspace) != before {
				t.Fatal("replay changed the ledger")
			}
		})
	}
}

func TestPreApprovalRehearsalEpicHistorySquashedEpic(t *testing.T) {
	t.Parallel()
	testSquashedEpic(t, false)
}

func TestPreApprovalRehearsalEpicHistorySquashedEpicWithEarlierSource(t *testing.T) {
	t.Parallel()
	testSquashedEpic(t, true)
}

func testSquashedEpic(t *testing.T, earlierSource bool) {
	t.Helper()
	first, task := epicMergePair(t)
	firstMerge := recordEpicHistoryMerge(t, first)
	second := secondEpicMergeFixture(t, first, task, firstMerge, false)
	tip := recordEpicHistoryMerge(t, second)
	ctx := context.Background()
	verify := func() error {
		return mergework.VerifyEpicRunBranches(ctx, second.options, second.epic, second.request.Target.RunID, second.runner(t))
	}
	before := startEventCount(t, second.f.workspace)
	if err := verify(); err != nil {
		t.Fatalf("two accounted merges refused: %v", err)
	}
	identityGit(t, second.f.workspace, "checkout", "--detach", first.request.Base)
	independent := reportCommit(t, second.f, "independent.md")
	identityGit(t, second.f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
	second.greenDefault(t, independent)
	if err := verify(); err != nil {
		t.Fatalf("independent default branch advance refused: %v", err)
	}
	runGitForTest(t, second.f.workspace, "merge", "--squash", tip)
	message := "Squash epic onto main"
	if earlierSource {
		// A source marker for the first merge must not hide the later
		// merge when its entire change is also present.
		message += "\n\n(cherry picked from commit " + firstMerge + ")"
	}
	runGitForTest(t, second.f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", message)
	replayed := strings.TrimSpace(identityGit(t, second.f.workspace, "rev-parse", "HEAD"))
	identityGit(t, second.f.workspace, "update-ref", "refs/remotes/origin/trunk", replayed)
	second.greenDefault(t, replayed)
	if err := verify(); err == nil || !strings.Contains(err.Error(), replayed) || !strings.Contains(err.Error(), tip) || !strings.Contains(err.Error(), second.request.Target.RunID) || !strings.Contains(err.Error(), first.task) || !strings.Contains(err.Error(), task) {
		t.Fatalf("epic run replayed as %s escaped detection: %v", replayed, err)
	}
	if startEventCount(t, second.f.workspace) != before {
		t.Fatal("epic squash changed the ledger")
	}
}

func TestPreApprovalRehearsalEpicHistoryExactEpicOnMain(t *testing.T) {
	t.Parallel()
	first, task := epicMergePair(t)
	firstMerge := recordEpicHistoryMerge(t, first)
	second := secondEpicMergeFixture(t, first, task, firstMerge, false)
	latest := recordEpicHistoryMerge(t, second)
	ctx := context.Background()
	verify := func() error {
		return mergework.VerifyEpicRunBranches(ctx, second.options, second.epic, second.request.Target.RunID, second.runner(t))
	}
	before := startEventCount(t, second.f.workspace)
	independent := practiceHistoryCommit(t, second, first.request.Base+"^{tree}", "Independent advance", first.request.Base)
	identityGit(t, second.f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
	second.greenDefault(t, independent)
	if err := verify(); err != nil {
		t.Fatalf("independent default branch advance refused: %v", err)
	}
	for _, reached := range []string{firstMerge, latest} {
		// Main retains its first parent's tree, so the refusal must come
		// from exact ancestry and name the latest reachable recorded merge.
		main := practiceHistoryCommit(t, second, independent+"^{tree}", "Merge epic history on main", independent, reached)
		identityGit(t, second.f.workspace, "update-ref", "refs/remotes/origin/trunk", main)
		second.greenDefault(t, main)
		err := verify()
		if err == nil || !strings.Contains(err.Error(), second.request.Target.RunID) || !strings.Contains(err.Error(), reached) || !strings.Contains(err.Error(), first.task) {
			t.Errorf("exact epic history through %s on main omitted the run, latest reachable merge or first task: %v", reached, err)
		}
		if err != nil && strings.Contains(err.Error(), task) != (reached == latest) {
			t.Errorf("exact epic history through %s on main misreported second task %s: %v", reached, task, err)
		}
	}
	if startEventCount(t, second.f.workspace) != before {
		t.Fatal("exact epic history observation changed the ledger")
	}
}

// Observe a task merge with actual fetched Git parents and tree.
func recordEpicHistoryMerge(t *testing.T, m *epicPermitFixture) string {
	t.Helper()
	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	merged := practiceHistoryCommit(t, m, m.tree, "Merge accounted task", m.request.Base, m.request.Head)
	m.mergedResponse(attempt)
	m.remote["pr"].(map[string]any)["mergeCommit"] = map[string]any{"oid": merged}
	m.remote["git/commits/"+merged] = map[string]any{"sha": merged, "tree": m.tree, "parents": []string{m.request.Base, m.request.Head}}
	m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, merged)
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic {
		t.Fatalf("accounted merge was refused: %+v, %v", observed, err)
	}
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/"+m.request.Target.Branch, merged)
	return merged
}

func TestPreApprovalRehearsalEpicHistorySquashedPendingBranch(t *testing.T) {
	t.Parallel()
	first, task := epicMergePair(t)
	base := recordEpicHistoryMerge(t, first)
	second := secondEpicMergeFixture(t, first, task, base, false)
	ctx := context.Background()
	verify := func() error {
		return mergework.VerifyEpicRunBranches(ctx, second.options, second.epic, second.request.Target.RunID, second.runner(t))
	}
	identityGit(t, second.f.workspace, "checkout", "--detach", first.request.Base)
	independent := reportCommit(t, second.f, "independent.md")
	identityGit(t, second.f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
	second.greenDefault(t, independent)
	before := startEventCount(t, second.f.workspace)
	if err := verify(); err != nil {
		t.Fatalf("independent default branch advance refused: %v", err)
	}
	permit := second.permit(t)
	// Squash the pending task branch including the first task's merge.
	// The second task's PR is still open against the epic.
	runGitForTest(t, second.f.workspace, "merge", "--squash", second.request.Head)
	runGitForTest(t, second.f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Squash pending epic branch onto main")
	replayed := strings.TrimSpace(identityGit(t, second.f.workspace, "rev-parse", "HEAD"))
	identityGit(t, second.f.workspace, "update-ref", "refs/remotes/origin/trunk", replayed)
	second.greenDefault(t, replayed)
	assertReplayRefusal := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), first.task) || !strings.Contains(err.Error(), base) || !strings.Contains(err.Error(), second.request.Target.RunID) || !strings.Contains(err.Error(), replayed) {
			t.Errorf("pending task branch %s replayed as %s escaped detection: %v", second.request.Head, replayed, err)
		}
	}
	assertReplayRefusal(verify())
	fresh, err := mergework.PrepareEpicMerge(ctx, second.options, second.request, second.runner(t))
	assertReplayRefusal(err)
	if err == nil {
		permit = fresh
	}
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, second.options, permit, second.runner(t))
	assertReplayRefusal(err)
	if attempt.ID != "" || startEventCount(t, second.f.workspace) != before {
		t.Fatalf("squashed pending branch allowed attempt %s to be written", attempt.ID)
	}
}

func TestPreApprovalRehearsalEpicHistorySquashedCheckedTaskAfterMerge(t *testing.T) {
	t.Parallel()
	testSquashedCheckedTaskAfterMerge(t, false)
}

func TestPreApprovalRehearsalEpicHistorySquashedCheckedBranch(t *testing.T) {
	t.Parallel()
	testSquashedCheckedTaskAfterMerge(t, true)
}

func testSquashedCheckedTaskAfterMerge(t *testing.T, wholeBranch bool) {
	t.Helper()
	m, task := epicMergePair(t)
	base := recordEpicHistoryMerge(t, m)
	identityGit(t, m.f.workspace, "checkout", "--detach", base)
	hold := claimReportTask(t, m.f, m.epic, task)
	lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "checked-second-start"), "task.start")
	first := reportCommit(t, m.f, "first.md")
	head := reportCommit(t, m.f, "second.md")
	lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "checked-second-check"), "check.execute")
	identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
	independent := reportCommit(t, m.f, "independent.md")
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
	m.greenDefault(t, independent)
	ctx := context.Background()
	verify := func() error {
		return mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t))
	}
	before := startEventCount(t, m.f.workspace)
	if err := verify(); err != nil {
		t.Fatalf("independent default branch advance refused: %v", err)
	}
	if wholeBranch {
		// Include the first task's recorded merge in the squash.
		runGitForTest(t, m.f.workspace, "merge", "--squash", head)
	} else {
		// Only the checked task's two commits are applied. The first task's
		// recorded epic merge is still absent from main.
		runGitForTest(t, m.f.workspace, "cherry-pick", "--no-commit", first, head)
	}
	runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Squash checked second task onto main")
	replayed := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", replayed)
	m.greenDefault(t, replayed)
	err := verify()
	if err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), replayed) {
		t.Fatalf("checked task %s replayed as %s escaped detection: %v", task, replayed, err)
	}
	if wholeBranch && (!strings.Contains(err.Error(), m.task) || !strings.Contains(err.Error(), m.request.Target.RunID) || !strings.Contains(err.Error(), base)) {
		t.Fatalf("checked branch replay %s omitted the earlier task or epic merge %s: %v", replayed, base, err)
	}
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("checked task squash changed the ledger")
	}
}

func TestPreApprovalRehearsalEpicHistoryCheckAtStartingCommit(t *testing.T) {
	t.Parallel()
	f, epic, task := replayCheckFixture(t)
	base := reportCommit(t, f, "baseline.md")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
	run := approveWithdrawalTestRun(t, f, epic)
	hold := reportStart(t, f, epic, task)
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	// The builder checked the original tip before doing any task work.
	// Reapplying preexisting main work must not be attributed to the task.
	identityGit(t, f.workspace, "checkout", "--detach", base)
	runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "revert", "--no-edit", base)
	runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "cherry-pick", "-x", base)
	tip := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", tip)
	branch := "epic/" + epic
	o := mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, Actor: "agent:loop"}
	m := &epicPermitFixture{remote: map[string]any{
		"":                    map[string]any{"full_name": practiceRepo, "default_branch": "trunk"},
		"git/ref/heads/trunk": practiceBranchRef("trunk", tip),
		"git/ref/heads/" + url.PathEscape(branch): practiceBranchRef(branch, base),
	}}
	before := startEventCount(t, f.workspace)
	if err := mergework.VerifyEpicRunBranches(context.Background(), o, epic, run["id"].(string), m.runner(t)); err != nil {
		t.Fatalf("preexisting main work was attributed to task %s: %v", task, err)
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("history observation changed the ledger")
	}
}

func replayCheckFixture(t *testing.T) (*statusFixture, string, string) {
	t.Helper()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	path := filepath.Join(f.workspace, ".fid.toml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeBackupTestFile(t, path, strings.ReplaceAll(string(raw), "checks = []", "checks = ['unit']")+"\n[checks.unit]\nrun = ['true']\ntimeout = '1m'\n")
	configureEpicTargetMerge(t, f)
	return f, epic, task
}
