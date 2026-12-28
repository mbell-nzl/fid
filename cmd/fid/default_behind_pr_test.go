package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

// Use a GitHub identity for the synthetic PR. The injected adapter never
// invokes real gh, and these tests perform no pushes.
func stubOpenUpdatePR(t *testing.T, f *statusFixture, task string) {
	t.Helper()
	runGitForTest(t, f.workspace, "remote", "set-url", "origin", "https://github.com/mbell-nzl/fid.git")
	f.nextRunner = func(ctx context.Context, args, env []string) github.Result {
		conn, err := reviewwork.OpenProjection(f.workspace)
		if err != nil {
			t.Fatal(err)
		}
		h, err := reviewrecord.LatestHandoff(conn, task)
		_ = conn.Close()
		if err != nil {
			t.Fatal(err)
		}
		facts := doneFactsForOpenPR(h.PR, h.Head, h.Base)
		return doneRunner(t, facts, nil)(ctx, args, env)
	}
}

func doneFactsForOpenPR(url, head, base string) doneeval.GitHubFacts {
	draft := true
	return doneeval.GitHubFacts{PR: &github.PullRequest{Draft: &draft, Number: 63, URL: url, State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: "trunk", HeadRef: "task"}}
}

func TestAssuredUpdateRequiresOpenPR(t *testing.T) {
	t.Parallel()
	for _, conflict := range []bool{false, true} {
		t.Run(fmt.Sprintf("conflict=%t", conflict), func(t *testing.T) {
			t.Parallel()
			f, task, _ := behindJudgeFixtureForLane(t, "assured")
			shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			h := shown["handoff"].(map[string]any)
			openRunner := f.nextRunner
			calls := 0
			f.nextRunner = func(ctx context.Context, args, env []string) github.Result {
				calls++
				return openRunner(ctx, args, env)
			}
			claimArgs := []string{"--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"}
			current, _ := lifecycleResult(t, f.run(claimArgs...), "next.claim")
			if current["kind"] != "none" || calls != 0 {
				t.Fatalf("current base queried GitHub or returned for an update: %v calls=%d", current, calls)
			}
			moveConflictDefault(t, f, conflict)
			status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
			guidance := "run the loop in the builder's worktree"
			var action string
			for _, raw := range status["needs_you"].([]any) {
				item := raw.(map[string]any)
				if item["kind"] == "default-behind" || item["kind"] == "default-conflict" {
					action, _ = item["next_action"].(string)
				}
			}
			if !strings.Contains(action, guidance) || !strings.Contains(action, "draft") {
				t.Errorf("Assured update JSON guidance=%q, want loop and draft prerequisite", action)
			}
			statusText := f.run("status")
			if statusText.err != nil || !strings.Contains(strings.Join(strings.Fields(statusText.stdout), " "), guidance) || !strings.Contains(statusText.stdout, "draft") {
				t.Errorf("Assured update text guidance=%+v, want loop and draft prerequisite", statusText)
			}
			before := startEventCount(t, f.workspace)
			for _, state := range []string{"unavailable", "MERGED", "CLOSED", "different head", "different repo", "different base branch", "malformed", "ready", "missing draft", "null draft", "malformed draft", "draft alias"} {
				facts := doneFactsForOpenPR(h["pr"].(string), h["head"].(string), h["base"].(string))
				switch state {
				case "MERGED":
					facts.PR.State, facts.PR.Merged = "MERGED", true
					now := f.clock().UTC()
					facts.PR.MergedAt = &now
					facts.PR.MergeCommit = strings.Repeat("a", 40)
				case "CLOSED":
					facts.PR.State = "CLOSED"
				case "different head":
					facts.PR.HeadSHA = strings.Repeat("b", 40)
				case "different repo":
					facts.PR.URL = "https://github.com/other/repo/pull/63"
				case "different base branch":
					facts.PR.BaseRef = "other"
				}
				f.nextRunner = func(ctx context.Context, args, env []string) github.Result {
					calls++
					if state == "unavailable" {
						return github.Result{ExitCode: 1, Stderr: []byte("offline fixture")}
					}
					if state == "malformed" {
						return github.Result{Stdout: []byte(`{"state":"OPEN"}`)}
					}
					response := doneRunner(t, facts, nil)(ctx, args, env)

					var fields map[string]any
					if err := json.Unmarshal(response.Stdout, &fields); err != nil {
						t.Fatal(err)
					}
					fields["isDraft"] = true
					switch state {
					case "ready":
						fields["isDraft"] = false
					case "missing draft":
						delete(fields, "isDraft")
					case "null draft":
						fields["isDraft"] = nil
					case "malformed draft":
						fields["isDraft"] = "true"
					case "draft alias":
						delete(fields, "isDraft")
						fields["IsDraft"] = true
					}
					raw, err := json.Marshal(fields)
					if err != nil {
						t.Fatal(err)
					}
					return github.Result{Stdout: raw}
				}
				previous := calls
				// Read-only previews must remain usable offline.
				peek, _ := lifecycleResult(t, f.run("--json", "next"), "next.get")
				lifecycleResult(t, f.run("--json", "status"), "project.status")
				if peek["kind"] != "rework" || calls != previous {
					t.Fatalf("%s: offline preview=%v calls=%d", state, peek, calls-previous)
				}
				got, event := lifecycleResult(t, f.run(claimArgs...), "next.claim")
				if got["kind"] != "none" || got["rework_unavailable"] == nil || event != nil || calls != previous+1 {
					t.Fatalf("%s: unsafe update claim=%v event=%v calls=%d", state, got, event, calls-previous)
				}
				after, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
				if after["issue"].(map[string]any)["status"] != "in_review" || after["handoff"].(map[string]any)["id"] != h["id"] || startEventCount(t, f.workspace) != before {
					t.Fatalf("%s: hand-off or journal changed: %v", state, after)
				}
			}
			// The remote request adds a window in which local evidence can
			// change. A successful response is only usable with its preview.
			advanced := emptyDefaultAdvance(t, f)
			f.nextRunner = func(ctx context.Context, args, env []string) github.Result {
				response := openRunner(ctx, args, env)
				runGitForTest(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", advanced)
				return response
			}
			stale, event := lifecycleResult(t, f.run(claimArgs...), "next.claim")
			if stale["kind"] != "none" || stale["rework_unavailable"] == nil || event != nil || startEventCount(t, f.workspace) != before {
				t.Fatalf("stale merge preview used after PR confirmation: %v event=%v", stale, event)
			}
			f.nextRunner = func(ctx context.Context, args, env []string) github.Result {
				response := openRunner(ctx, args, env)
				advanceBehindDefault(t, f, "default moved during PR observation")
				return response
			}
			stale, event = lifecycleResult(t, f.run(claimArgs...), "next.claim")
			if stale["kind"] != "none" || stale["rework_unavailable"] == nil || event != nil || startEventCount(t, f.workspace) != before {
				t.Fatalf("stale merge preview used after PR confirmation and tree change: %v event=%v", stale, event)
			}
			f.nextRunner = func(ctx context.Context, args, env []string) github.Result {
				response := openRunner(ctx, args, env)
				runGitForTest(t, f.workspace, "branch", "-m", "renamed-during-confirmation")
				return response
			}
			stale, event = lifecycleResult(t, f.run(claimArgs...), "next.claim")
			if stale["kind"] != "none" || stale["rework_unavailable"] == nil || event != nil || startEventCount(t, f.workspace) != before {
				t.Fatalf("stale branch used after PR confirmation: %v event=%v", stale, event)
			}
			runGitForTest(t, f.workspace, "branch", "-m", "task")
			f.nextRunner = openRunner
			got, _ := lifecycleResult(t, f.run(claimArgs...), "next.claim")
			want := "default-behind"
			if conflict {
				want = "default-conflict"
			}
			if got["kind"] != "rework" || got["rework"].(map[string]any)["cause"] != want {
				t.Fatalf("confirmed open PR did not return to builder: %v", got)
			}
		})
	}
}

// Prepare a different default tip with identical contents. Only the ref
// observation changes, so a check of paths or attributes cannot catch it.
func emptyDefaultAdvance(t *testing.T, f *statusFixture) string {
	t.Helper()
	other := gittest.AddWorktree(t, f.workspace)
	runGitForTest(t, other, "checkout", "--detach", "origin/trunk")
	runGitForTest(t, other, "commit", "--allow-empty", "-m", "Advance default without changing its tree")
	return strings.TrimSpace(identityGit(t, other, "rev-parse", "HEAD"))
}

// A tree already in the default's history is not evidence about this PR.
// The same change could have reached default independently of the open PR.
func TestAssuredOpenPRWithIntegratedTreeCanReturn(t *testing.T) {
	t.Parallel()
	f, task, _ := behindJudgeFixtureForLane(t, "assured")
	head := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	other := gittest.AddWorktree(t, f.workspace)
	runGitForTest(t, other, "checkout", "--detach", "origin/trunk")
	runGitForTest(t, other, "merge", "--squash", head)
	runGitForTest(t, other, "commit", "-qm", "Integrate an equivalent change independently")
	runGitForTest(t, other, "diff", "--exit-code", head, "HEAD")
	runGitForTest(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	claimed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if claimed["kind"] != "rework" || claimed["task"].(map[string]any)["id"] != task || claimed["rework"].(map[string]any)["cause"] != "default-behind" {
		t.Fatalf("open PR stranded by equivalent Git tree: %v", claimed)
	}
}
