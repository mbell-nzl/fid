//go:build fid_epic_rehearsal

package main

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalEpicHistoryCherryPickMergeSource(t *testing.T) {
	t.Parallel()
	for _, encoding := range []string{"UTF-8", "UTF-16LE"} {
		t.Run(encoding, func(t *testing.T) {
			t.Parallel()
			testEpicHistoryCherryPickMergeSource(t, encoding)
		})
	}
}

func testEpicHistoryCherryPickMergeSource(t *testing.T, encoding string) {
	t.Helper()
	var source string
	m := newEpicPermitFixtureWithWork(t, "human:mark", "assured", true, true, true, nil, nil, func(f *statusFixture) string {
		base := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
		reportCommit(t, f, "first.md")
		side := practiceHistoryCommit(t, &epicPermitFixture{f: f}, base+"^{tree}", "Empty side commit", base)
		runGitForTest(t, f.workspace, "merge", "--no-ff", "--no-commit", side)
		source = reportCommit(t, f, "merge-only.md")
		return reportCommit(t, f, "last.md")
	})
	ctx := context.Background()
	verify := func() error {
		return mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t))
	}
	identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
	independent := reportCommit(t, m.f, "independent.md")
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
	m.greenDefault(t, independent)
	if err := verify(); err != nil {
		t.Fatalf("independent main advance refused: %v", err)
	}
	permit := m.permit(t)
	before := startEventCount(t, m.f.workspace)

	// A merge's own delta is outside content matching. Its explicit source
	// marker still identifies a commit of the task, even before the task
	// itself is merged into the epic.
	runGitForTest(t, m.f.workspace, "-c", "commit.gpgsign=false", "cherry-pick", "-x", "-m", "1", source)
	replayed := strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", "HEAD"))
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", replayed)
	m.greenDefault(t, replayed)
	// Only change how Git displays commit messages. The source marker,
	// commit graph, branch tips and open PR are identical in either case.
	identityGit(t, m.f.workspace, "config", "--local", "i18n.logOutputEncoding", encoding)
	assertRefusal := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), m.task) || !strings.Contains(err.Error(), source) || !strings.Contains(err.Error(), replayed) || !strings.Contains(err.Error(), "named as a cherry-pick source") {
			t.Errorf("merge %s of task %s cherry-picked as %s escaped detection: %v", source, m.task, replayed, err)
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
		t.Fatalf("marked task merge allowed attempt %s to be written", attempt.ID)
	}

	// An unrelated descendant has no source marker of its own. Both
	// branch tips now identify it, while the offending pick is in history.
	setHistoricalMain(t, m, reportCommit(t, m.f, "after-pick.md"))
	assertHistoricalLandingRefused(t, m, permit, m.task, source, replayed, "named as a cherry-pick source")
}

func TestPreApprovalRehearsalEpicHistoryCherryPickEmptyCheckedSource(t *testing.T) {
	t.Parallel()
	f, epic, task := replayCheckFixture(t)
	run := approveWithdrawalTestRun(t, f, epic)
	base := run["base"].(map[string]any)["commit"].(string)
	hold := reportStart(t, f, epic, task)
	runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "Empty task commit")
	source := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	identityGit(t, f.workspace, "checkout", "--detach", base)
	independent := reportCommit(t, f, "independent.md")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
	branch := "epic/" + epic
	m := &epicPermitFixture{remote: map[string]any{
		"":                    map[string]any{"full_name": practiceRepo, "default_branch": "trunk"},
		"git/ref/heads/trunk": practiceBranchRef("trunk", independent),
		"git/ref/heads/" + url.PathEscape(branch): practiceBranchRef(branch, base),
	}}
	o := mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, Actor: "agent:loop"}
	verify := func() error {
		return mergework.VerifyEpicRunBranches(context.Background(), o, epic, run["id"].(string), m.runner(t))
	}
	before := startEventCount(t, f.workspace)
	if err := verify(); err != nil {
		t.Fatalf("independent main advance with empty checked commit refused: %v", err)
	}
	runGitForTest(t, f.workspace, "-c", "commit.gpgsign=false", "cherry-pick", "-x", "--allow-empty", source)
	replayed := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", replayed)
	m.greenDefault(t, replayed)
	if err := verify(); err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), source) || !strings.Contains(err.Error(), replayed) || !strings.Contains(err.Error(), "named as a cherry-pick source") {
		t.Errorf("empty commit %s of task %s cherry-picked as %s escaped detection: %v", source, task, replayed, err)
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("history observation changed the ledger")
	}
}

func TestPreApprovalRehearsalEpicHistoryDivergentDefault(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	ctx := context.Background()
	verify := func() error {
		return mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t))
	}
	base := m.request.Base
	independent := practiceHistoryCommit(t, m, base+"^{tree}", "Independent descendant", base)
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
	m.greenDefault(t, independent)
	if err := verify(); err != nil {
		t.Fatalf("independent descendant of run base refused: %v", err)
	}
	permit := m.permit(t)
	before := startEventCount(t, m.f.workspace)

	// Main now has a sibling of the run base with an identical tree and
	// matching fetched and remote tips. Only ancestry can expose the break.
	divergent := practiceHistoryCommit(t, m, base+"^{tree}", "Replace run base", base+"^")
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", divergent)
	m.greenDefault(t, divergent)
	assertRefusal := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "no longer descends from run base") || !strings.Contains(err.Error(), base) || !strings.Contains(err.Error(), divergent) {
			t.Errorf("default tip %s diverged from run base %s and escaped detection: %v", divergent, base, err)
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
		t.Fatalf("divergent default tip allowed attempt %s to be written", attempt.ID)
	}
}
