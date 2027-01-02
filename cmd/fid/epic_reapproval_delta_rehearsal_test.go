//go:build fid_epic_rehearsal

package main

import (
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestReapprovalRehearsalValidationAndLinkDelta(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Unchanged validation", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "unchanged"), "epic.validation.add")
	addPlanCriterion(t, f, task, "Unchanged criterion", 1)
	approveTestEpic(t, f, epic)
	original := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if original.err != nil {
		t.Fatalf("initial approval: %#v", original)
	}
	runID := decodeCanonicalResult(t, original.stdout)["run"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "lane"), "issue.update")
	blocker, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Outside blocker", "--lane", "standard", "--actor", "human:mark", "--idempotency-key", "blocker"), "issue.create")
	blockerID := blocker["issue"].(map[string]any)["id"].(string)
	linkPlanBlocker(t, f, blockerID, task)
	lifecycleResult(t, f.run("--json", "epic", "validation", "update", epic, "V1", "--claim", "Changed validation", "--verifier", "review:code", "--after-landing", "Needs installation", "--actor", "human:mark", "--idempotency-key", "change-validation"), "epic.validation.update")
	commitPlanDocument(t, f, "docs/recipe.md", "Read the new recipe\n")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "New validation", "--verifier", "human", "--recipe", "docs/recipe.md", "--actor", "human:mark", "--idempotency-key", "new-validation"), "epic.validation.add")
	assertPreApprovalPermission(t, f, epic, runID, "paused")
	r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if r.err != nil {
		t.Fatalf("re-approval: %#v", r)
	}
	preview := strings.Join(strings.Fields(r.stderr), " ")
	for _, want := range []string{
		task + " lane: routine → assured", blockerID,
		"V1 validation claim: Entire result works → Changed validation",
		"V1 validation after landing: (absent) → Needs installation",
		"New validation", "docs/recipe.md", "+Read the new recipe",
	} {
		if !strings.Contains(preview, want) {
			t.Fatalf("delta missing %q: %s", want, preview)
		}
	}
	for _, absent := range []string{"Unchanged validation", "Unchanged criterion"} {
		if strings.Contains(preview, absent) {
			t.Fatalf("delta repeated %q: %s", absent, preview)
		}
	}
	assertPreApprovalPermission(t, f, epic, runID, "current")
	approvalID := decodeCanonicalResult(t, r.stdout)["reapproval"].(map[string]any)["id"].(string)
	report, _ := lifecycleResult(t, f.run("--json", "epic", "report", epic), "epic.report")
	reportFact(t, report, "PLAN CHANGES", "", "Ordinary epic approval history")
	reportFact(t, report, "PLAN CHANGES", "", "first full-plan approval", "human:mark")
	reportFact(t, report, "PLAN CHANGES", "", "Validation revision history for pre-approved run", runID)
	reportFact(t, report, "PLAN CHANGES", "", "V1", "Changed validation", "confirmed by approval", approvalID, "human:mark")
	reportFact(t, report, "PLAN CHANGES", "", "V2", "Unchanged validation", "confirmed by approval", runID, "human:mark")
}

func TestReapprovalRehearsalProtectedPathChange(t *testing.T) {
	t.Parallel()
	f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml", "old/**"]`, "")
	r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if r.err != nil {
		t.Fatalf("initial approval: %#v", r)
	}
	initial := decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)
	runID := initial["id"].(string)
	initialCommit := initial["base"].(map[string]any)["commit"].(string)
	changed := changePreApprovalPaths(t, f, `[".fid.toml", "old/**"]`, `[".fid.toml", "new/**"]`)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", changed)
	assertPreApprovalPermission(t, f, epic, runID, "paused", "protected paths changed")
	r = runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if r.err != nil || !strings.Contains(r.stderr, "old/**") || !strings.Contains(r.stderr, "new/**") {
		t.Fatalf("protected paths delta: %#v", r)
	}
	approval := decodeCanonicalResult(t, r.stdout)["reapproval"].(map[string]any)
	if approval["source"].(map[string]any)["commit"] != changed {
		t.Fatalf("new approval source: %v", approval)
	}
	assertPreApprovalPermission(t, f, epic, runID, "current")
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	permission, err := epicrun.RequireCurrent(q, f.workspace, epic, runID)
	if err != nil || permission.Base.Commit != initialCommit || len(permission.ProtectedPaths) != 2 || permission.ProtectedPaths[1] != "new/**" {
		t.Fatalf("re-approved permission: %+v, %v", permission, err)
	}
}
