package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

// Populate both epics with real, distinct records. A filter that accidentally
// reads the other epic or task must now change the complete list of facts.
func TestEpicReportScope(t *testing.T) {
	t.Parallel()
	f, epic := epicReportFixture(t)
	appendPolicy(t, f.workspace, "\n[checks.smoke]\nrun=['true']\ntimeout='1m'\n")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Other epic", "--scheduling", "prioritised", "--actor", "human:mark", "--idempotency-key", "other-epic"), "issue.create")
	otherEpic := created["issue"].(map[string]any)["id"].(string)
	// Both validations have ordinal 1 and revision 1, but different verifiers.
	// They must be verified while the epics have no open tasks.
	for _, v := range []struct{ epic, claim, verifier string }{
		{epic, "Target validation", "check:unit"},
		{otherEpic, "Other validation", "check:smoke"},
	} {
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", v.epic, "--claim", v.claim, "--verifier", v.verifier, "--actor", "human:mark", "--idempotency-key", "validation-"+v.epic), "epic.validation.add")
		lifecycleResult(t, f.run("--json", "epic", "validation", "verify", v.epic, "--actor", "agent:builder", "--idempotency-key", "verify-"+v.epic), "epic.validation.verify")
	}
	task := epicReportTask(t, f, epic, "Target work")
	otherTask := epicReportTask(t, f, otherEpic, "Other work")
	approveTestEpic(t, f, otherEpic)
	readEpicReport(t, f, epic, "other-approval-only")
	approveTestEpic(t, f, epic)

	recordScopedTask(t, f, otherEpic, otherTask, "other", "claude/opus-5.5", true)
	addScopedBlocker(t, f, otherEpic, otherTask, "other-blocker", true)
	addScopedBlocker(t, f, otherEpic, otherTask, "unlinked-candidate", false)

	// Begin the target's change on the current default in its own worktree.
	target := *f
	target.workspace = gittest.AddWorktree(t, f.workspace)
	identityGit(t, target.workspace, "checkout", "--detach", "origin/trunk")
	// The second hand-off also freezes a different policy. Reading the first
	// snapshot by mistake would omit the target's Standard-only check gap.
	path := filepath.Join(target.workspace, ".fid.toml")
	raw := string(mustReadCommandFile(t, path))
	raw = strings.Replace(raw, "[lanes.standard]\nchecks = ['unit']", "[lanes.standard]\nchecks = ['smoke']", 1)
	raw = strings.Replace(raw, "defined_by = ['checks/**']", "defined_by = ['checks/target.sh']", 1)
	writeBackupTestFile(t, path, raw)
	identityGit(t, target.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, target.workspace))
	recordScopedTask(t, &target, epic, task, "target", "codex/gpt-6.1-sol", false)
	addScopedBlocker(t, &target, epic, task, "target-blocker", true)
	readEpicReport(t, &target, epic, "target")
	readEpicReport(t, &target, otherEpic, "other")
}

func addScopedBlocker(t *testing.T, f *statusFixture, epic, task, title string, linked bool) {
	t.Helper()
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--title", title, "--lane", "standard", "--actor", "agent:builder", "--idempotency-key", title), "issue.create")
	if linked {
		linkPlanBlocker(t, f, created["issue"].(map[string]any)["id"].(string), task)
	}
}

func recordScopedTask(t *testing.T, f *statusFixture, epic, task, label, model string, conflict bool) {
	t.Helper()
	actor := "agent:" + label + "-builder"
	claim := func(kind string) string {
		t.Helper()
		result, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--epic", epic, "--actor", actor, "--model", model), "next.claim")
		if result["kind"] != kind || result["task"].(map[string]any)["id"] != task {
			t.Fatalf("claim for %s: %v", task, result)
		}
		return result["hold"].(map[string]any)["id"].(string)
	}
	hold := claim("new")
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", actor, "--idempotency-key", "start-"+label), "task.start")
	lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", actor, "--waiting", "Question from "+label, "--idempotency-key", "question-"+label), "hold.park")
	lifecycleResult(t, f.run("--json", "answer", task, "Answer for "+label, "--actor", "human:mark", "--idempotency-key", "answer-"+label), "task.answer")
	hold = claim("resume")
	reportCommit(t, f, "checks/"+label+".sh", "notes.md")
	handoff := func(phase string) {
		t.Helper()
		lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", actor, "--idempotency-key", "check-"+label+phase), "check.execute")
		reviewHandoffTask(t, f, "handoff-"+label+phase, task)
		waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", "standard"))
		input := reviewInput()
		input["reviewer"].(map[string]any)["session_id"] = label + phase
		finding := reviewFinding("minor")
		finding["summary"] = "Finding for " + label + phase
		input["findings"] = []any{finding}
		lifecycleResult(t, recordReviewTask(t, f, input, "review-"+label+phase, "human:courier", task), "review.record")
	}
	handoff("-initial")
	if conflict {
		moveConflictDefault(t, f, true)
		// Even a waived Assured hand-off requires a confirmed draft before
		// returning to its builder. Supply the fixture's source ref and PR.
		identityGit(t, f.workspace, "switch", "-c", "task")
		origin := strings.TrimSpace(identityGit(t, f.workspace, "remote", "get-url", "origin"))
		stubOpenUpdatePR(t, f, task)
		hold = claim("rework")
		identityGit(t, f.workspace, "remote", "set-url", "origin", origin)
		f.nextRunner = nil
		runGitForTest(t, f.workspace, "merge", "-s", "ours", "--no-edit", "origin/trunk")
		handoff("-resolved")
	}
	recordScopedMerge(t, f, task, label)
}

func recordScopedMerge(t *testing.T, f *statusFixture, task, label string) {
	t.Helper()
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	handoff := shown["handoff"].(map[string]any)["id"].(string)
	origin := strings.TrimSpace(identityGit(t, f.workspace, "remote", "get-url", "origin"))
	remote := doneFacts(t, f, task)
	identityGit(t, f.workspace, "remote", "set-url", "origin", origin)
	// Record a distinct merge and CI run for each hand-off through the stub
	// facts adapter. No GitHub command is needed.
	remote.PR.MergeCommit = strings.Repeat("a", 40)
	runID := int64(101)
	if label == "other" {
		remote.PR.MergeCommit = strings.Repeat("b", 40)
		runID = 202
	}
	ci := completedCI(*remote.PR)
	ci.Runs[0].ID = runID
	ci.Runs[0].URL = fmt.Sprintf("https://github.com/mbell-nzl/fid/actions/runs/%d", runID)
	ci.Runs[0].Conclusion = "success"
	opts := mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, TaskID: task, Actor: "human:observer", Clock: time.Now}
	merge, err := mergework.RecordMerge(opts, handoff, *remote.PR, remote.HeadTree)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mergework.RecordCI(opts, merge.ID, remote.PR.BaseRepository, ci); err != nil {
		t.Fatal(err)
	}
}
