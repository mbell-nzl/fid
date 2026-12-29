//go:build fid_epic_rehearsal

package main

import (
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestPreApprovalRehearsalReviewClaimTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind, lane, path, stream string
	}{
		{"review", "standard", "work.go", "primary"},
		{"judge", "routine", "notes.md", "judge"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			t.Parallel()
			for _, binding := range []string{"ordinary", "ordinary-recorded", "current", "current-recorded", "prior-run"} {
				t.Run(binding, func(t *testing.T) {
					t.Parallel()
					assertRunReviewClaim(t, tc.kind, tc.lane, tc.path, tc.stream, binding)
				})
			}
		})
	}
}

func assertRunReviewClaim(t *testing.T, kind, lane, path, stream, binding string) {
	t.Helper()
	f, epic, task := preApprovalFixtureWithTask(t, "sequential", `[".fid.toml"]`, "", "human:mark", lane)
	configureEpicTargetMerge(t, f)
	approveTestEpic(t, f, epic)
	preApprove := func() map[string]any {
		t.Helper()
		approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
		if approved.err != nil {
			t.Fatalf("pre-approval: %#v", approved)
		}
		return decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)
	}
	withdraw := func() {
		t.Helper()
		lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop run"), "epic.withdraw")
		if rebuilt := f.run("rebuild"); rebuilt.err != nil {
			t.Fatalf("rebuild after withdrawal: %#v", rebuilt)
		}
	}
	var run, originalRun map[string]any
	ordinary := binding == "ordinary" || binding == "ordinary-recorded"
	branch := "epic/" + epic
	if !ordinary {
		run = preApprove()
	}
	hold := reportStart(t, f, epic, task)
	head := reportCommit(t, f, path)
	url := "https://github.com/example/practice/pull/63"
	args := []string{"--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", url}
	var handed map[string]any
	if ordinary {
		handed, _ = lifecycleResult(t, f.run(args...), "task.handoff")
		run = preApprove()
	} else {
		facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: url, State: "OPEN", HeadSHA: head, BaseSHA: run["base"].(map[string]any)["commit"].(string), BaseRef: branch}}
		handed, _ = lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), args...), "task.handoff")
		if binding == "prior-run" {
			originalRun = run
			withdraw()
			run = preApprove()
		}
	}
	linked := *f
	linked.workspace = gittest.AddWorktree(t, f.workspace)
	previewArgs := []string{"--json", "next", "--epic", epic, "--actor", "agent:sol-judge"}
	claimArgs := append(append([]string{}, previewArgs...), "--claim", "--model", "openai/gpt-6.1-sol")
	before := startEventCount(t, f.workspace)
	preview, _ := lifecycleResult(t, linked.run(previewArgs...), "next.get")
	claimed, _ := lifecycleResult(t, linked.run(claimArgs...), "next.claim")
	if binding == "current" || binding == "current-recorded" {
		for _, got := range []map[string]any{preview, claimed} {
			assertRunReviewWork(t, got, task, kind, stream, handed["handoff_id"])
			target := got["target"].(map[string]any)
			if target["run_id"] != run["id"] || target["branch"] != branch {
				t.Fatalf("matching review work lost its target: %v", got)
			}
		}
		if claimed["hold"] == nil {
			t.Fatalf("matching review work was not reserved: %v", claimed)
		}

	} else {
		assertNoRunReviewWork(t, preview)
		assertNoRunReviewWork(t, claimed)
		if startEventCount(t, f.workspace) != before {
			t.Fatal("mismatched hand-off recorded a review claim")
		}
	}
	// Review evidence can also be recorded directly for an earlier hand-off.
	// Even a MERGE call for an old ordinary hand-off cannot make the work
	// eligible for the default branch after the run is withdrawn.
	if binding == "ordinary-recorded" || binding == "current-recorded" {
		in := reviewInput()
		in["reviewer"] = map[string]any{"actor": "agent:sol-judge", "model": "openai/gpt-6.1-sol", "session_id": "run-review"}
		if kind == "judge" {
			in = judgeInput("MERGE")
			delete(in, "lane_raise")
		}
		lifecycleResult(t, recordReviewTask(t, &linked, in, "run-round", "agent:sol-judge", task), "review.record")
	}
	withdraw()
	before = startEventCount(t, f.workspace)
	after, _ := lifecycleResult(t, linked.run(claimArgs...), "next.claim")
	assertNoRunReviewWork(t, after)
	if startEventCount(t, f.workspace) != before {
		t.Fatal("withdrawn run recorded a review claim")
	}
	if originalRun != nil {
		// With two withdrawn runs, the existing receipt still identifies
		// the first run that actually received the hand-off.
		run = originalRun
	}
	assertWithdrawnRunTarget(t, f, task, run)
	facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: url, HeadSHA: head, BaseSHA: handed["base"].(string), BaseRef: "trunk"}}
	markTargetMerged(t, f, &facts, head)
	assertRunCannotFinish(t, &linked, task, handed["handoff_id"].(string), branch, facts)
}

func assertRunReviewWork(t *testing.T, got map[string]any, task, kind, stream string, handoff any) {
	t.Helper()
	if got["kind"] != kind || got["task"].(map[string]any)["id"] != task || got["review"].(map[string]any)["stream"] != stream || got["review"].(map[string]any)["handoff"].(map[string]any)["id"] != handoff {
		t.Fatalf("want %s work for matching hand-off: %v", stream, got)
	}
}

func assertNoRunReviewWork(t *testing.T, got map[string]any) {
	t.Helper()
	if got["kind"] != "none" || got["task"] != nil || got["hold"] != nil || got["review"] != nil {
		t.Fatalf("mismatched or withdrawn hand-off offered review work: %v", got)
	}
}
