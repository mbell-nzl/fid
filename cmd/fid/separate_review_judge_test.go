package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestSeparateReviewJudgeLifecycle(t *testing.T) {
	t.Parallel()
	now := time.Now().Add(time.Minute)
	f, task := canonicalReviewFixtureWithClock(t, "assured", false, func() time.Time { return now }, func(f *statusFixture) {
		setSeparateReviewPolicy(t, f, true)
	})
	builder := f.workspace
	reviewer := gittest.AddWorktree(t, builder)
	f.workspace = reviewer
	assertReviewWork(t, selectionNext(t, f, ""), task, "primary")
	lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
	for _, actor := range []string{"agent:builder", "agent:reviewer"} {
		if got := selectionNext(t, f, actor); got["kind"] != "none" {
			t.Fatalf("non-independent judge: %v", got)
		}
	}
	got := selectionNext(t, f, "agent:sol-judge")
	if got["kind"] != "judge" || got["task"].(map[string]any)["id"] != task {
		t.Fatalf("no judge after primary approval: %v", got)
	}
	hold := got["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "heartbeat", "--hold", hold, "--actor", "agent:sol-judge"), "hold.heartbeat")
	f.workspace = gittest.AddWorktree(t, builder)
	if got := selectionNext(t, f, "agent:other-judge"); got["kind"] != "none" {
		t.Fatalf("double judge reservation: %v", got)
	}
	f.workspace = reviewer
	in := judgeInput("MERGE")
	delete(in, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, f, in, "judge", "agent:sol-judge", task), "review.record")
	if got := selectionNext(t, f, "agent:sol-judge"); got["kind"] != "none" {
		t.Fatalf("judge served twice: %v", got)
	}
	if got := f.run("--json", "heartbeat", "--hold", hold, "--actor", "agent:sol-judge"); got.err == nil || !strings.Contains(got.stderr, "hold-not-current") {
		t.Fatalf("recording did not end judge reservation: %+v", got)
	}
}

func TestSeparateReviewJudgePolicyFrozenAtHandoff(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, frozen, later string }{
		{"default then disabled", "", "false"},
		{"enabled then disabled", "true", "false"},
		{"disabled then enabled", "false", "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			now := time.Now().Add(time.Minute)
			f, task := canonicalReviewFixtureWithClock(t, "assured", false, func() time.Time { return now }, func(f *statusFixture) {
				setJudgeSeparateReviewPolicy(t, f, tc.frozen)
			})
			lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
			setJudgeSeparateReviewPolicy(t, f, tc.later)
			// Consume today's policy so the latest snapshot differs from the
			// one frozen at hand-off, without reserving work in this worktree.
			selectionNext(t, f, "agent:observer")
			f.workspace = gittest.AddWorktree(t, f.workspace)
			in := judgeInput("MERGE")
			delete(in, "lane_raise")
			if tc.frozen != "false" {
				assertReviewWork(t, selectionNext(t, f, ""), task, "separate")
				before := startEventCount(t, f.workspace)
				got := recordReviewTask(t, f, in, "early-judge", "agent:sol-judge", task)
				if got.err == nil || !strings.Contains(got.stderr, "judge requires satisfied reviews") || startEventCount(t, f.workspace) != before {
					t.Fatalf("judge before required separate review: %+v", got)
				}
				separate := reviewInput()
				separate["stream"] = "separate"
				separate["reviewer"].(map[string]any)["session_id"] = "separate-session"
				lifecycleResult(t, recordReviewTask(t, f, separate, "separate", "human:courier", task), "review.record")
			}
			if got := selectionNext(t, f, ""); got["kind"] != "judge" {
				t.Fatalf("no judge under frozen review policy: %v", got)
			}
			lifecycleResult(t, recordReviewTask(t, f, in, "judge", "agent:sol-judge", task), "review.record")
			if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
				t.Fatal(err)
			}
			listed, _ := lifecycleResult(t, f.run("--json", "review", "list", task), "review.list")
			rounds := listed["rounds"].([]any)
			last := rounds[len(rounds)-1].(map[string]any)
			if last["stream"] != "judge" || last["sealed"] != true || last["current"] != true {
				t.Fatalf("replay lost current sealed judge: %v", listed)
			}
		})
	}
}

func setJudgeSeparateReviewPolicy(t *testing.T, f *statusFixture, value string) {
	t.Helper()
	path := filepath.Join(f.workspace, ".fid.toml")
	raw := string(readWorkspaceFixtureFile(t, path))
	raw = strings.ReplaceAll(raw, "\nseparate_review = false", "")
	raw = strings.ReplaceAll(raw, "\nseparate_review = true", "")
	if value != "" {
		raw = strings.Replace(raw, "[lanes.assured]", "[lanes.assured]\nseparate_review = "+value, 1)
	}
	writeBackupTestFile(t, path, raw)
	runGitForTest(t, f.workspace, "add", ".fid.toml")
	runGitForTest(t, f.workspace, "commit", "--allow-empty", "-m", "Set project review count")
	runGitForTest(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
}
