//go:build fid_epic_rehearsal

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalEpicHistorySquashWithNotes(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixtureWithWork(t, "human:mark", "assured", true, true, true, nil, nil, func(f *statusFixture) string {
		reportCommit(t, f, "work.go")
		return reportCommit(t, f, "work_test.go")
	})
	ctx := context.Background()
	verify := func() error {
		return mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t))
	}
	identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
	independent := reportCommit(t, m.f, "independent.md")
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
	m.greenDefault(t, independent)
	permit := m.permit(t)
	before := startEventCount(t, m.f.workspace)
	if err := verify(); err != nil {
		t.Fatalf("independent default advance refused: %v", err)
	}

	// Keep the task PR open against the epic. The manual squash contains the
	// whole task and an independently added file, with no cherry-pick marker.
	runGitForTest(t, m.f.workspace, "merge", "--squash", m.request.Head)
	replayed := reportCommit(t, m.f, "release-notes.md")
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", replayed)
	m.greenDefault(t, replayed)
	assertRefusal := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), m.task) || !strings.Contains(err.Error(), replayed) {
			t.Errorf("task %s squashed with notes as %s escaped detection: %v", m.task, replayed, err)
		}
	}
	assertRefusal(verify())
	fresh, err := mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t))
	assertRefusal(err)
	if err == nil {
		permit = fresh
	}
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t))
	assertRefusal(err)
	if attempt.ID != "" || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("squash with notes allowed attempt %s to be written", attempt.ID)
	}

	// A later unrelated commit keeps the squash reachable but introduces
	// none of its changes. The earlier offending commit must still be named.
	setHistoricalMain(t, m, reportCommit(t, m.f, "after-squash.md"))
	assertHistoricalLandingRefused(t, m, permit, m.task, replayed)
}

func TestPreApprovalRehearsalEpicHistoryShallowSecondParent(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	ctx := context.Background()
	verify := func() error {
		return mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t))
	}
	// The second parent has one extra commit above the task. Marking that
	// parent shallow hides the task, and the merge uses the first parent's
	// tree, so there is no replay of its change in the visible graph.
	side := practiceHistoryCommit(t, m, m.tree, "Unrelated side commit", m.request.Head)
	independent := practiceHistoryCommit(t, m, m.request.Base+"^{tree}", "Independent advance", m.request.Base)
	merged := practiceHistoryCommit(t, m, independent+"^{tree}", "Merge side on main", independent, side)
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", merged)
	m.greenDefault(t, merged)
	before := startEventCount(t, m.f.workspace)
	shallow := filepath.Join(m.f.workspace, ".git", "shallow")
	writeBackupTestFile(t, shallow, side+"\n")
	if err := verify(); err == nil || !strings.Contains(err.Error(), "requires complete Git history") || !strings.Contains(err.Error(), m.request.Target.RunID) {
		t.Errorf("shallow second parent %s hiding task %s at %s was accepted: %v", side, m.task, m.request.Head, err)
	}
	if err := os.Remove(shallow); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err == nil || !strings.Contains(err.Error(), m.task) || !strings.Contains(err.Error(), m.request.Head) {
		t.Errorf("complete second-parent history hiding task %s at %s was accepted: %v", m.task, m.request.Head, err)
	}
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("shallow history observation changed the ledger")
	}
}

func TestPreApprovalRehearsalEpicHistoryTaskBranchMergeDelta(t *testing.T) {
	t.Parallel()
	for _, handoff := range []bool{false, true} {
		name := "checked head"
		if handoff {
			name = "handed off"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, epic, task := replayCheckFixture(t)
			run := approveWithdrawalTestRun(t, f, epic)
			base := run["base"].(map[string]any)["commit"].(string)
			hold := reportStart(t, f, epic, task)
			reportCommit(t, f, "work.go")
			m := &epicPermitFixture{f: f, epic: epic, task: task,
				options: mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, Actor: "agent:loop"}}
			// The second parent has no task change. An independent file is
			// introduced during the merge, so only its first-parent delta
			// would mistake that file for a single commit of the task.
			side := practiceHistoryCommit(t, m, base+"^{tree}", "Empty side commit", base)
			runGitForTest(t, f.workspace, "merge", "--no-ff", "--no-commit", side)
			head := reportCommit(t, f, "independent.md")
			branch := "epic/" + epic
			pr := &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: branch}
			m.facts = doneeval.GitHubFacts{PR: pr}
			m.tree = strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", head+"^{tree}"))
			lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
			if handoff {
				lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, m.facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", pr.URL), "task.handoff")
			}
			identityGit(t, f.workspace, "checkout", "--detach", base)
			independent := reportCommit(t, f, "independent.md")
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
			m.remote = m.greenResponses(t)
			m.greenDefault(t, independent)
			before := startEventCount(t, f.workspace)
			if err := mergework.VerifyEpicRunBranches(context.Background(), m.options, epic, run["id"].(string), m.runner(t)); err != nil {
				t.Fatalf("independent main change %s attributed to task merge %s: %v", independent, head, err)
			}
			if startEventCount(t, f.workspace) != before {
				t.Fatal("history observation changed the ledger")
			}
		})
	}
}

func TestPreApprovalRehearsalEpicHistoryEditedCopyWithoutSource(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
	reportCommit(t, m.f, "independent.md")
	runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "cherry-pick", m.request.Head)
	writeBackupTestFile(t, filepath.Join(m.f.workspace, "work.go"), "Edited task content\n")
	runGitForTest(t, m.f.workspace, "add", "work.go")
	runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "--amend", "--no-edit")
	tip := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", tip)
	m.greenDefault(t, tip)
	before := startEventCount(t, m.f.workspace)
	// This is the documented limit of the content comparison. The own
	// line has changed, the commit has no source marker, and its PR is open.
	if err := mergework.VerifyEpicRunBranches(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t)); err != nil {
		t.Fatalf("edited copy %s was treated as an unchanged replay: %v", tip, err)
	}
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("history observation changed the ledger")
	}
}

// PDN-b040fd accepts the limit of a clean Git three-way comparison:
// a manual copy can contain the task's exact changed lines yet conflict
// when an independent edit adjoins them.
func TestPreApprovalRehearsalEpicHistoryAdjacentLineCopy(t *testing.T) {
	t.Parallel()
	const original = "package practice\n\n// Original comment\nconst Value = 1\n"
	changed := strings.Replace(original, "Value = 1", "Value = 2", 1)
	independent := strings.Replace(original, "Original comment", "Updated comment", 1)
	copied := strings.Replace(independent, "Value = 1", "Value = 2", 1)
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
			return commitWork(f, changed, "Change value")
		})
	ctx := context.Background()
	verify := func() error {
		return mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t))
	}
	setDefault := func(sha string) {
		identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", sha)
		m.greenDefault(t, sha)
	}
	identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
	setDefault(commitWork(m.f, independent, "Independent adjacent comment edit"))
	before := startEventCount(t, m.f.workspace)
	if err := verify(); err != nil {
		t.Fatalf("independent adjacent edit refused: %v", err)
	}
	m.permit(t)

	// Copy only the exact task change, leaving its PR open against the epic
	// and with neither the original commit identity nor a source marker.
	replayed := commitWork(m.f, copied, "Manual value change")
	setDefault(replayed)
	out, err := exec.Command("git", "-C", m.f.workspace, "merge-tree", "--write-tree", "--name-only", "--no-messages", replayed, m.request.Head).CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(out), "work.go") {
		t.Fatalf("expected an adjacent-line conflict applying the recorded change: %v: %s", err, out)
	}

	if err := verify(); err != nil {
		t.Fatalf("conflicting manual copy is outside content matching: %v", err)
	}
	permit := m.permit(t)
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("history and permission observations changed the ledger")
	}
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t))
	if err != nil || attempt.ID == "" || startEventCount(t, m.f.workspace) != before+1 {
		t.Fatalf("documented conflicting-copy limit: attempt=%q, err=%v", attempt.ID, err)
	}
}

// A prior ordinary hand-off needs the exact commit guard even when no run
// check has recorded that head. An earlier commit of the task is also on
// main, but the recorded hand-off head should be named.
func TestPreApprovalRehearsalEpicHistoryExactEarlierHandoff(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	configureEpicTargetMerge(t, f)
	approveTestEpic(t, f, epic)
	hold := reportStart(t, f, epic, task)
	reportCommit(t, f, "ordinary-first.md")
	head := reportCommit(t, f, "ordinary-second.md")
	prURL := "https://github.com/example/practice/pull/63"
	lifecycleResult(t, f.run("--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "ordinary-handoff", "--pr", prURL), "task.handoff")
	run := approveWithdrawalTestRun(t, f, epic)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", head)
	before := startEventCount(t, f.workspace)
	o := mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, Actor: "agent:loop"}
	err := mergework.VerifyEpicRunBranches(context.Background(), o, epic, run["id"].(string), func(context.Context, []string, []string) github.Result {
		t.Fatal("exact handed-off head on main contacted GitHub")
		return github.Result{}
	})
	if err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), head) || startEventCount(t, f.workspace) != before {
		t.Fatalf("exact hand-off head %s of task %s on main escaped detection: %v", head, task, err)
	}
}

// A cumulative branch change can survive even when no single task's entire
// change survives. Keep the cumulative comparisons for that case too.
func TestPreApprovalRehearsalEpicHistoryNetEpicBranch(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"checked", "handed off", "merged"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			first, task := epicMergePairWithWork(t, func(f *statusFixture) string {
				return reportCommit(t, f, "work.go", "temporary.md")
			})
			base := recordEpicHistoryMerge(t, first)
			removeTemporary := func(f *statusFixture) string {
				runGitForTest(t, f.workspace, "rm", "temporary.md")
				runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Remove temporary file")
				return strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
			}
			m := first
			var head string
			if state == "checked" {
				identityGit(t, m.f.workspace, "checkout", "--detach", base)
				hold := claimReportTask(t, m.f, m.epic, task)
				lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "second-start"), "task.start")
				head = removeTemporary(m.f)
				lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "second-check"), "check.execute")
			} else {
				m = secondEpicMergeFixtureWithWork(t, first, task, base, false, removeTemporary)
				head = m.request.Head
				if state == "merged" {
					head = recordEpicHistoryMerge(t, m)
				}
			}
			ctx := context.Background()
			verify := func() error {
				return mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t))
			}
			identityGit(t, m.f.workspace, "checkout", "--detach", first.request.Base)
			independent := reportCommit(t, m.f, "independent.md")
			identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
			m.greenDefault(t, independent)
			before := startEventCount(t, m.f.workspace)
			if err := verify(); err != nil {
				t.Fatalf("independent advance was refused: %v", err)
			}
			runGitForTest(t, m.f.workspace, "merge", "--squash", head)
			runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Squash cumulative change")
			replayed := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
			identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", replayed)
			m.greenDefault(t, replayed)
			subject := task
			if state == "merged" {
				subject = m.request.Target.RunID
			}
			if err := verify(); err == nil || !strings.Contains(err.Error(), subject) || !strings.Contains(err.Error(), head) || !strings.Contains(err.Error(), replayed) || startEventCount(t, m.f.workspace) != before {
				t.Fatalf("cumulative branch %s of %s replayed as %s escaped detection: %v", head, subject, replayed, err)
			}
		})
	}
}

// A later merge must not hide an earlier cumulative change, even when
// that prefix contains no whole individual task change new to main.
func TestPreApprovalRehearsalEpicHistoryEarlierCumulativeMerge(t *testing.T) {
	t.Parallel()
	var tasks []string
	first := newEpicPermitFixtureWithWork(t, "human:mark", "assured", true, true, true, nil, func(f *statusFixture, epic, _ string) {
		for _, sequence := range []string{"2", "3"} {
			created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", sequence, "--title", "Work "+sequence, "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "task-"+sequence), "issue.create")
			tasks = append(tasks, created["issue"].(map[string]any)["id"].(string))
		}
	}, func(f *statusFixture) string {
		return reportCommit(t, f, "work.go", "temporary.md")
	})
	base := recordEpicHistoryMerge(t, first)
	second := secondEpicMergeFixtureWithWork(t, first, tasks[0], base, false, func(f *statusFixture) string {
		runGitForTest(t, f.workspace, "rm", "temporary.md")
		runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Remove temporary file")
		return strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	})
	middle := recordEpicHistoryMerge(t, second)
	third := nextEpicMergeFixtureWithWork(t, second, tasks[1], middle, false, 65, "third", func(f *statusFixture) string {
		return reportCommit(t, f, "third.go")
	})
	third.greenDefault(t, first.request.Base)
	recordEpicHistoryMerge(t, third)
	root := third.f.workspace
	identityGit(t, root, "checkout", "--detach", first.request.Base)
	setHistoricalMain(t, third, reportCommit(t, third.f, "independent.md"))
	verify := func() error {
		return mergework.VerifyEpicRunBranches(context.Background(), third.options, third.epic, third.request.Target.RunID, third.runner(t))
	}
	before := startEventCount(t, root)
	if err := verify(); err != nil {
		t.Fatalf("independent advance with three accounted merges refused: %v", err)
	}

	// Copy only the middle prefix: the first task's temporary file is
	// absent, the second task's deletion was already present at the run
	// base, and the third task's file is absent. The run and its middle
	// merge receipt must be named even if a checked version also matches.
	runGitForTest(t, root, "merge", "--squash", middle)
	runGitForTest(t, root, "-c", "commit.gpgsign=false", "commit", "-m", "Squash earlier epic prefix")
	replayed := strings.TrimSpace(identityGit(t, root, "rev-parse", "HEAD"))
	setHistoricalMain(t, third, replayed)
	err := verify()
	if err == nil || !strings.Contains(err.Error(), "epic run "+third.request.Target.RunID) || !strings.Contains(err.Error(), middle) || !strings.Contains(err.Error(), replayed) {
		t.Fatalf("earlier epic prefix %s copied as %s escaped detection: %v", middle, replayed, err)
	}
	if startEventCount(t, root) != before {
		t.Fatal("earlier cumulative merge observation changed the ledger")
	}
}
