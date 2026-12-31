//go:build fid_epic_rehearsal

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/mergework"
)

func TestPreApprovalRehearsalEpicHistoryCheckedPrefix(t *testing.T) {
	t.Parallel()
	for _, laterBase := range []bool{false, true} {
		name := "starting base"
		if laterBase {
			name = "later merge base"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var initial, checked string
			work := func(f *statusFixture) string {
				current := selectionNext(t, f, "")
				task := current["task"].(map[string]any)["id"].(string)
				hold := humanJourneyHold(t, f, task)
				initial = reportCommit(t, f, "prefix.go", "temporary.md")
				runGitForTest(t, f.workspace, "rm", "temporary.md")
				runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Remove temporary file")
				checked = strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
				lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "prefix-check"), "check.execute")
				return reportCommit(t, f, "prefix_test.go")
			}
			var m *epicPermitFixture
			var nextTask, start string
			if laterBase {
				first, task := epicMergePair(t)
				start = first.request.Base
				base := recordEpicHistoryMerge(t, first)
				m = secondEpicMergeFixtureWithWork(t, first, task, base, false, work)
			} else {
				m, nextTask = epicMergePairWithWork(t, work)
				start = m.request.Base
			}
			testCheckedPrefixHistory(t, m, nextTask, start, initial, checked)
		})
	}
}

func testCheckedPrefixHistory(t *testing.T, m *epicPermitFixture, nextTask, start, initial, checked string) {
	t.Helper()
	identityGit(t, m.f.workspace, "checkout", "--detach", start)
	independent := reportCommit(t, m.f, "independent.md")
	setMain := func(fixture *epicPermitFixture, tip string) {
		identityGit(t, fixture.f.workspace, "update-ref", "refs/remotes/origin/trunk", tip)
		fixture.greenDefault(t, tip)
	}
	setMain(m, independent)
	permit := m.permit(t)
	// Squash just the intermediate checked version. Neither single commit
	// nor the complete hand-off matches it. The task's PR remains targeted
	// at the epic. In the later-base case, omit the earlier task's work.
	runGitForTest(t, m.f.workspace, "cherry-pick", "--no-commit", initial, checked)
	runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Squash checked prefix onto main")
	replayed := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	setMain(m, replayed)
	assertCheckedPrefixRefusal(t, m, m.task, checked, replayed, "pending", &permit)

	// Restore the independent tip so the original task can merge normally.
	// Then expose exactly the same squash after the checked head has become
	// an ancestor of the epic. The next task must also be unable to merge.
	setMain(m, independent)
	merged := recordEpicHistoryMerge(t, m)
	if nextTask == "" {
		setMain(m, replayed)
		assertCheckedPrefixRefusal(t, m, m.task, checked, replayed, "merged", nil)
		return
	}
	next := secondEpicMergeFixture(t, m, nextTask, merged, false)
	next.greenDefault(t, independent)
	nextPermit := next.permit(t)
	setMain(next, replayed)
	assertCheckedPrefixRefusal(t, next, m.task, checked, replayed, "merged", &nextPermit)
}

func assertCheckedPrefixRefusal(t *testing.T, m *epicPermitFixture, task, checked, replayed, phase string, permit *mergework.EpicMergePermit) {
	t.Helper()
	ctx := context.Background()
	before := startEventCount(t, m.f.workspace)
	assertRefusal := func(gate string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), checked) || !strings.Contains(err.Error(), replayed) {
			t.Errorf("%s %s: checked prefix %s of task %s replayed as %s escaped detection: %v", phase, gate, checked, task, replayed, err)
		}
	}
	assertRefusal("run", mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t)))
	if permit != nil {
		fresh, err := mergework.PrepareEpicMerge(ctx, m.options, m.request, m.runner(t))
		assertRefusal("permit", err)
		if err == nil {
			*permit = fresh
		}
		attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, *permit, m.runner(t))
		assertRefusal("attempt", err)
		if attempt.ID != "" {
			t.Errorf("%s checked prefix allowed attempt %s to be written", phase, attempt.ID)
		}
	}
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("checked prefix observation changed the ledger")
	}
}

func TestPreApprovalRehearsalEpicHistoryCheckAtAccountedMerge(t *testing.T) {
	t.Parallel()
	m, task := epicMergePair(t)
	base := recordEpicHistoryMerge(t, m)
	identityGit(t, m.f.workspace, "checkout", "--detach", base)
	hold := claimReportTask(t, m.f, m.epic, task)
	lifecycleResult(t, m.f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "baseline-start"), "task.start")
	lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "baseline-check"), "check.execute")
	// The second task checked the epic's starting tree without changing it.
	// Squashing the first task's work onto main must identify the first task
	// and its recorded merge without attributing that work to the second.
	identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
	reportCommit(t, m.f, "independent.md")
	runGitForTest(t, m.f.workspace, "merge", "--squash", base)
	runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "commit", "-m", "Squash first task onto main")
	replayed := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", replayed)
	m.greenDefault(t, replayed)
	before := startEventCount(t, m.f.workspace)
	err := mergework.VerifyEpicRunBranches(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t))
	if err == nil || !strings.Contains(err.Error(), m.task) || !strings.Contains(err.Error(), base) || !strings.Contains(err.Error(), replayed) || !strings.Contains(err.Error(), m.request.Target.RunID) || strings.Contains(err.Error(), task) {
		t.Errorf("squash of first task %s at %s misattributed to second task %s: %v", m.task, replayed, task, err)
	}
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("baseline check observation changed the ledger")
	}
}
