//go:build fid_epic_rehearsal

package main

import (
	"path/filepath"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestPreApprovalRehearsalReapprovedTaskTarget(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	configureEpicTargetMerge(t, f)
	const path = "docs/brief.md"
	commitPlanDocument(t, f, path, "Original brief\n")
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "brief"), "issue.update")
	run := approveWithdrawalTestRun(t, f, epic)
	newCommit := commitPlanDocument(t, f, path, "Reapproved brief\n")
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "Added by re-approval", "--lane", "routine", "--actor", "agent:planner", "--idempotency-key", "added"), "issue.create")
	added := created["issue"].(map[string]any)["id"].(string)
	reapproved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if reapproved.err != nil {
		t.Fatalf("re-approval: %#v", reapproved)
	}
	approvalID := decodeCanonicalResult(t, reapproved.stdout)["reapproval"].(map[string]any)["id"]
	outside, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Outside the approved plan", "--lane", "routine", "--actor", "agent:planner", "--idempotency-key", "outside"), "issue.create")
	outsideID := outside["issue"].(map[string]any)["id"]
	status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
	outsidePrompt := false
	for _, item := range status["needs_you"].([]any) {
		need := item.(map[string]any)
		if need["kind"] != "accept" {
			continue
		}
		id := need["subject"].(map[string]any)["id"]
		if id == added {
			t.Fatalf("status requests individual acceptance for a newly signed task: %v", need)
		}
		outsidePrompt = outsidePrompt || id == outsideID
	}
	if !outsidePrompt {
		t.Fatal("status omitted the acceptance prompt for work outside the signed plan")
	}

	linked := *f
	linked.workspace = gittest.AddWorktree(t, f.workspace)
	hold := claimReportTask(t, &linked, epic, task)
	started, _ := lifecycleResult(t, linked.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	brief := started["approved_brief"].(map[string]any)
	if brief["approval_id"] != approvalID || brief["commit"] != newCommit || brief["path"] != path {
		t.Fatalf("first start did not bind the revised plan: %v", brief)
	}
	checked, _ := lifecycleResult(t, linked.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	branch := "epic/" + epic
	head := reportCommit(t, &linked, "notes.md")
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: run["base"].(map[string]any)["commit"].(string), BaseRef: branch}}
	handed, _ := lifecycleResult(t, runEpicTargetHandoff(t, &linked, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", facts.PR.URL), "task.handoff")
	for _, result := range []map[string]any{started, checked, handed} {
		target := result["target"].(map[string]any)
		if target["run_id"] != run["id"] || target["branch"] != branch {
			t.Fatalf("re-approval changed the branch or run identity: %v", result)
		}
	}

	// A newly signed task with no work receipt must retain the target even
	// if moved out of the epic after re-approval, then withdrawn.
	other, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Other epic", "--scheduling", "prioritised", "--actor", "human:mark", "--idempotency-key", "other"), "issue.create")
	otherID := other["issue"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "issue", "move", added, "--epic", otherID, "--reason", "Move task", "--actor", "human:mark", "--idempotency-key", "move"), "issue.move")
	assertWithdrawnRunTarget(t, f, added, run)
	withdrawTestRun(t, f, epic)
	assertWithdrawnRunTarget(t, &linked, task, run)
	assertWithdrawnRunTarget(t, &linked, added, run)
	facts.PR.BaseRef = "trunk"
	assertRunCannotFinish(t, &linked, task, handed["handoff_id"].(string), branch, facts)
	assertRunCannotFinish(t, &linked, added, "HOF-abcdef", branch, facts)

	archive := filepath.Join(t.TempDir(), "reapproved-target.zip")
	lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
	imported := *f
	imported.workspace = gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported.workspace, "--json", "export", "import", archive, "--repository", imported.workspace, "--idempotency-key", "import-target"), "export.import")
	assertWithdrawnRunTarget(t, &imported, added, run)
	assertGoverningBrief(t, &imported, task, newCommit, approvalID)
}
