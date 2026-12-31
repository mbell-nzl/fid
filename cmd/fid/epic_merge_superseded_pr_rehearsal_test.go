//go:build fid_epic_rehearsal

package main

import (
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
)

func TestPreApprovalRehearsalEpicMergeSupersededPRRetargeted(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	oldURL := m.request.PR
	oldPR := m.remote["pr"].(map[string]any)
	oldPR["headRefName"] = "previous-task"

	changed, _ := lifecycleResult(t, recordReviewTask(t, m.f, changesInput("primary"), "replace-pr", "agent:reviewer", m.task), "review.record")
	finding := changed["round"].(map[string]any)["findings"].([]any)[0].(map[string]any)["id"].(string)
	claimed, _ := lifecycleResult(t, m.f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol", "--epic", m.epic), "next.claim")
	if claimed["kind"] != "rework" || claimed["task"].(map[string]any)["id"] != m.task {
		t.Fatalf("expected rework of %s: %v", m.task, claimed)
	}
	hold := claimed["hold"].(map[string]any)["id"].(string)
	identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
	head := reportCommit(t, m.f, "replacement.go")
	pr := &github.PullRequest{Number: 65, URL: "https://github.com/example/practice/pull/65", State: "OPEN", HeadSHA: head, BaseSHA: m.request.Base, BaseRef: m.request.Target.Branch, Body: "## Rollback\nRevert the replacement merge."}
	facts := doneeval.GitHubFacts{PR: pr}
	lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "replacement-check"), "check.execute")
	handoff, _ := lifecycleResult(t, runEpicTargetHandoff(t, m.f, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "replacement-handoff", "--pr", pr.URL), "task.handoff")
	lifecycleResult(t, m.f.run("--json", "finding", "close", finding, "--actor", "human:mark", "--reason", "Reviewed replacement work", "--idempotency-key", "replacement-close"), "finding.close")

	// Qualify the distinct replacement PR itself for permission to merge.
	// The first PR is still open against the epic on its own head branch.
	m.request.HandoffID, m.request.Head, m.request.PR = handoff["handoff_id"].(string), head, pr.URL
	m.facts, m.tree = facts, strings.TrimSpace(identityGit(t, m.f.workspace, "rev-parse", head+"^{tree}"))
	m.remote = m.greenResponses(t)
	m.remote["pr/63"] = oldPR
	for _, stream := range []string{"primary", "separate"} {
		review := reviewInput()
		review["stream"] = stream
		review["reviewer"].(map[string]any)["session_id"] = "replacement-" + stream
		lifecycleResult(t, recordReviewTask(t, m.f, review, "replacement-"+stream, "agent:reviewer", m.task), "review.record")
	}
	judge := judgeInput("MERGE")
	delete(judge, "lane_raise")
	judge["reviewer"].(map[string]any)["session_id"] = "replacement-judge"
	lifecycleResult(t, recordReviewTask(t, m.f, judge, "replacement-judge", "agent:sol-judge", m.task), "review.record")
	permit := m.permit(t)
	// Retarget only the superseded PR, leaving both branch tips and the
	// qualifying replacement PR fixed after permission was granted.
	oldPR["baseRefName"] = "trunk"
	assertHistoricalLandingRefused(t, m, permit, m.task, oldURL, "base-branch mismatch", "got trunk")
}
