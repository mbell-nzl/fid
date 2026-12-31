//go:build fid_epic_rehearsal

package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalEpicMergePermit(t *testing.T) {
	t.Parallel()
	fixture := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	before := startEventCount(t, fixture.f.workspace)
	permit, err := mergework.PrepareEpicMerge(context.Background(), fixture.options, fixture.request, fixture.runner(t))
	if err != nil {
		t.Fatalf("eligible epic task refused: %v", err)
	}
	if permit.Request != fixture.request || permit.ApprovalID != fixture.request.Target.RunID || permit.TaskID != fixture.task || permit.Tree != fixture.tree {
		t.Fatalf("unexpected permit: %+v", permit)
	}
	if permit.CI.RunID != 23 || permit.CI.Attempt != 1 || permit.CI.ArtifactID != 45 || permit.CI.TestedCommit != practiceTestedCommit || len(permit.CheckIDs) != 1 || len(permit.ReviewIDs) != 3 {
		t.Fatalf("missing evidence binding: %+v", permit)
	}
	if rebuilt := fixture.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	// The loop can recheck from another worktree even when its checkout is at
	// the epic base. Permission names the committed proposal, not current HEAD.
	linked := gittest.AddWorktree(t, fixture.f.workspace)
	identityGit(t, linked, "checkout", "--detach", fixture.request.Base)
	fixture.options.WorkspaceRoot = linked
	sent := 0
	if err := mergework.RecheckEpicMerge(context.Background(), fixture.options, permit, fixture.runner(t), func(fresh mergework.EpicMergePermit) error {
		sent++
		if !reflect.DeepEqual(fresh, permit) {
			t.Fatalf("attempt got another permit: %+v", fresh)
		}
		return nil
	}); err != nil || sent != 1 {
		t.Fatalf("unchanged merge refused: %d attempts, %v", sent, err)
	}
	if startEventCount(t, fixture.f.workspace) != before {
		t.Fatal("permission check modified the ledger")
	}
}

type epicPermitFixture struct {
	f          *statusFixture
	epic, task string
	options    mergework.Options
	request    mergework.EpicMergeRequest
	facts      doneeval.GitHubFacts
	remote     map[string]any
	tree       string
}

func newEpicPermitFixture(t *testing.T, lane, path string, primary, separate, judge bool, policyEdits ...func(string) string) *epicPermitFixture {
	t.Helper()
	return newEpicPermitFixtureWithMainMove(t, lane, path, primary, separate, judge, nil, policyEdits...)
}

func newEpicPermitFixtureWithMainMove(t *testing.T, lane, path string, primary, separate, judge bool, mainMove func(*statusFixture, string), policyEdits ...func(string) string) *epicPermitFixture {
	t.Helper()
	return newEpicPermitFixtureWithSetup(t, "human:mark", lane, path, primary, separate, judge, mainMove, nil, policyEdits...)
}

func newEpicPermitFixtureWithSetup(t *testing.T, taskActor, lane, path string, primary, separate, judge bool, mainMove func(*statusFixture, string), setup func(*statusFixture, string, string), policyEdits ...func(string) string) *epicPermitFixture {
	t.Helper()
	return newEpicPermitFixtureWithWork(t, taskActor, lane, primary, separate, judge, mainMove, setup, func(f *statusFixture) string {
		return reportCommit(t, f, path)
	}, policyEdits...)
}

func newEpicPermitFixtureWithWork(t *testing.T, taskActor, lane string, primary, separate, judge bool, mainMove func(*statusFixture, string), setup func(*statusFixture, string, string), work func(*statusFixture) string, policyEdits ...func(string) string) *epicPermitFixture {
	t.Helper()
	f, epic, task := preApprovalFixtureWithTask(t, "sequential", `[".fid.toml", "protected/**"]`, "", taskActor, lane)
	policyPath := filepath.Join(f.workspace, ".fid.toml")
	original, err := os.ReadFile(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	configured := strings.ReplaceAll(string(original), "checks = []", "checks = ['unit']")
	configured = strings.Replace(configured, "test_adequacy = []", "test_adequacy = ['**/*.go']", 1)
	configured += "\n[checks.unit]\nrun = ['true']\ntimeout = '1m'\ndefined_by = ['Makefile']\n"
	for _, edit := range policyEdits {
		configured = edit(configured)
	}
	writeBackupTestFile(t, policyPath, configured)
	configureEpicTargetMerge(t, f)
	if setup != nil {
		setup(f, epic, task)
	}
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approval: %#v", approved)
	}
	run := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)
	hold := reportStart(t, f, epic, task)
	head := work(f)
	base := run["base"].(map[string]any)["commit"].(string)
	if mainMove != nil {
		mainMove(f, base)
	}
	branch := "epic/" + epic
	pr := &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: branch, Body: "## Rollback\nRevert the merge."}
	facts := doneeval.GitHubFacts{PR: pr}
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	handoff, _ := lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", pr.URL), "task.handoff")
	if primary {
		lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "agent:reviewer", task), "review.record")
	}
	if separate {
		in := reviewInput()
		in["stream"] = "separate"
		in["reviewer"].(map[string]any)["session_id"] = "separate-session"
		lifecycleResult(t, recordReviewTask(t, f, in, "separate", "agent:reviewer", task), "review.record")
	}
	if judge {
		in := judgeInput("MERGE")
		delete(in, "lane_raise")
		lifecycleResult(t, recordReviewTask(t, f, in, "judge", "agent:sol-judge", task), "review.record")
	}
	fixture := &epicPermitFixture{f: f, epic: epic, task: task,
		options: mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, TaskID: task, Actor: "agent:loop", Clock: f.clock},
		request: mergework.EpicMergeRequest{HandoffID: handoff["handoff_id"].(string), PR: pr.URL, Head: head, Base: base, Target: epicrecord.TaskTarget{RunID: run["id"].(string), Branch: branch}},
		facts:   facts, tree: strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", head+"^{tree}"))}
	fixture.remote = fixture.greenResponses(t)
	return fixture
}
