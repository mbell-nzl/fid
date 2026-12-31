//go:build fid_epic_rehearsal

package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/mergework"
)

func TestPreApprovalRehearsalEpicHistoryIntermediateHandoff(t *testing.T) {
	t.Parallel()
	m, version, main := historicalVersionFixture(t, "hand-off", historicalPhase{superseded: true}, "")
	// The original PR #63 and the other task's newer PR #64 surround
	// replacement PR #65 in the recorded hand-offs. The replacement has
	// no check of its head, so only its hand-off supplies replay evidence.
	replacement := m.remote["pr/65"].(map[string]any)["headRefOid"].(string)
	permit := m.permit(t)
	root := m.f.workspace
	identityGit(t, root, "checkout", "--detach", main)
	runGitForTest(t, root, "-c", "commit.gpgsign=false", "cherry-pick", replacement)
	replayed := strings.TrimSpace(identityGit(t, root, "rev-parse", "HEAD"))
	setHistoricalMain(t, m, replayed)
	assertHistoricalLandingRefused(t, m, permit, version.task, replacement, replayed, "already reached main")
}

func TestPreApprovalRehearsalEpicHistoryIntermediatePRRetargeted(t *testing.T) {
	t.Parallel()
	m, version, _ := historicalVersionFixture(t, "hand-off", historicalPhase{superseded: true}, "")
	permit := m.permit(t)
	// Only the middle hand-off's PR changes, while the original PR and
	// the qualifying other task's PR stay open against the epic.
	pr := m.remote["pr/65"].(map[string]any)
	pr["baseRefName"] = "trunk"
	assertHistoricalLandingRefused(t, m, permit, version.task, pr["url"].(string), "base-branch mismatch", "got trunk")
}

func TestPreApprovalRehearsalEpicHistoryMultipleCherryPickSources(t *testing.T) {
	t.Parallel()
	m, version, main := historicalVersionFixture(t, "hand-off", historicalPhase{}, "")
	// The only relevant marker is between two unrelated sources. No
	// commit here changes the tree, so content matching cannot refuse it.
	unrelated := fmt.Sprintf("Independent sources\n\n(cherry picked from commit %s)\n(cherry picked from commit %s)", m.request.Base, main)
	independent := practiceHistoryCommit(t, m, main+"^{tree}", unrelated, main)
	setHistoricalMain(t, m, independent)
	if err := mergework.VerifyEpicRunBranches(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t)); err != nil {
		t.Fatalf("unrelated source markers refused: %v", err)
	}
	permit := m.permit(t)
	message := fmt.Sprintf("Mixed sources\n\n(cherry picked from commit %s)\n(cherry picked from commit %s)\n(cherry picked from commit %s)", m.request.Base, version.merge, main)
	replayed := practiceHistoryCommit(t, m, independent+"^{tree}", message, independent)
	setHistoricalMain(t, m, replayed)
	assertHistoricalLandingRefused(t, m, permit, version.task, version.merge, replayed, "named as a cherry-pick source")

	// When both markers name task commits, both tasks must be identified.
	// Start again from the independent commit so the previous source
	// cannot mask a missing marker in this candidate.
	message = fmt.Sprintf("Two task sources\n\n(cherry picked from commit %s)\n(cherry picked from commit %s)", version.merge, m.request.Head)
	replayed = practiceHistoryCommit(t, m, independent+"^{tree}", message, independent)
	setHistoricalMain(t, m, replayed)
	assertHistoricalLandingRefused(t, m, permit, version.task, version.merge, m.task, m.request.Head, replayed, "named as a cherry-pick source")
}
