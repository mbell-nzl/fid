//go:build fid_epic_rehearsal

package main

import (
	"context"
	"maps"
	"net/url"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergework"
)

func TestPreApprovalRehearsalExactPRReadStopsRun(t *testing.T) {
	t.Parallel()
	for _, read := range []struct {
		name   string
		number int
	}{{"initial", 1}, {"final", 2}, {"recheck initial", 3}, {"recheck final", 4}} {
		t.Run(read.name, func(t *testing.T) {
			t.Parallel()
			for _, problem := range []struct {
				name, reason, detail string
				changes              map[string]any
				durable              bool
			}{
				{"retargeted", "base-branch mismatch", "got trunk", map[string]any{"baseRefName": "trunk"}, true},
				{"merged elsewhere", "merged as unaccounted commit", practiceTestedCommit + " into trunk", map[string]any{"baseRefName": "trunk", "state": "MERGED", "mergedAt": "2026-12-25T10:11:00Z", "mergeCommit": map[string]any{"oid": practiceTestedCommit}}, true},
				{"merged into epic", "merged as unaccounted commit", practiceTestedCommit + " into epic/", map[string]any{"state": "MERGED", "mergedAt": "2026-12-25T10:11:00Z", "mergeCommit": map[string]any{"oid": practiceTestedCommit}}, true},
				{"malformed state", "unknown PR state", "", map[string]any{"baseRefName": "trunk", "state": "UNKNOWN"}, false},
				{"malformed draft", "isDraft", "", map[string]any{"baseRefName": "trunk", "isDraft": nil}, false},
				{"closed", "base-branch mismatch", "", map[string]any{"baseRefName": "trunk", "state": "CLOSED"}, false},
				{"unavailable", "GitHub unavailable", "", nil, false},
			} {
				t.Run(problem.name, func(t *testing.T) {
					t.Parallel()
					m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
					pr := m.remote["pr"].(map[string]any)
					runner := m.runner(t)
					exactReads := 0
					observed := false
					duringRead := func(ctx context.Context, args, env []string) github.Result {
						if len(args) == 7 && args[0] == "pr" && args[1] == "view" && strings.Contains(args[6], "isDraft") {
							exactReads++
							if exactReads == read.number {
								observed = true
								if problem.changes == nil {
									return github.Result{ExitCode: 1, Stderr: []byte("API request failed")}
								}
								changed := maps.Clone(pr)
								maps.Copy(changed, problem.changes)
								m.remote["pr"] = changed
								response := runner(ctx, args, env)
								m.remote["pr"] = pr
								return response
							}
						}
						return runner(ctx, args, env)
					}
					before := startEventCount(t, m.f.workspace)
					attempt, err := mergework.RecordEpicTaskMerge(context.Background(), m.options, m.request, duringRead)
					if !observed || attempt.ID != "" || err == nil || !strings.Contains(err.Error(), problem.reason) {
						t.Fatalf("expected exact PR read refusal: attempt=%s, observed=%v, err=%v", attempt.ID, observed, err)
					}
					verify := func() error {
						return mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, runner)
					}
					if !problem.durable {
						if startEventCount(t, m.f.workspace) != before {
							t.Fatal("unconfirmed violation recorded a stop")
						}
						if err := verify(); err != nil {
							t.Fatalf("valid response should allow retry: %v", err)
						}
						assertRunCurrent(t, m)
						return
					}
					assertRunStopped(t, m, m.request.PR, problem.reason, problem.detail, "withdraw")
					if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
						t.Fatalf("rebuild: %#v", rebuilt)
					}
					if err := verify(); err == nil || !strings.Contains(err.Error(), problem.reason) {
						t.Fatalf("repairing the PR erased the confirmed violation: %v", err)
					}
					assertRunStopped(t, m, m.task, m.request.PR, problem.reason, problem.detail, "withdraw")
				})
			}
		})
	}
}

func TestPreApprovalRehearsalConcurrentHistoryStopSurvivesCIClear(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"CI", "history"} {
		t.Run(first, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			pr := m.remote["pr"].(map[string]any)
			runner := m.runner(t)
			base := m.request.Base
			key := "actions/runs?head_sha=" + base + "&per_page=100&page=1&branch=trunk&event=push"
			runs := m.remote[key].(map[string]any)["runs"].([]github.WorkflowRun)
			verify := func(r github.Runner) error {
				return mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, r)
			}
			before := startEventCount(t, m.f.workspace)
			var observed bool
			var outerError string
			var overlapping github.Runner
			if first == "CI" {
				outerError = "base-branch mismatch"
				overlapping = func(ctx context.Context, args, env []string) github.Result {
					if !observed && len(args) == 7 && args[0] == "pr" && args[1] == "view" {
						pr["baseRefName"] = "trunk"
						response := runner(ctx, args, env)
						observed = true
						pr["baseRefName"] = m.request.Target.Branch
						runs[0].Conclusion = "failure"
						if err := verify(runner); err == nil || !strings.Contains(err.Error(), "default branch CI is not green") {
							t.Fatalf("concurrent red CI not refused: %v", err)
						}
						assertRunStopped(t, m, "default branch CI", "fid merge clear")
						runs[0].Conclusion, runs[0].Attempt = "success", 2
						return response
					}
					return runner(ctx, args, env)
				}
			} else {
				outerError = "default branch CI is not green"
				runs[0].Conclusion = "failure"
				overlapping = func(ctx context.Context, args, env []string) github.Result {
					response := runner(ctx, args, env)
					if !observed && len(args) > 5 && args[5] == "repos/"+practiceRepo+"/"+key {
						observed = true
						pr["baseRefName"] = "trunk"
						if err := verify(runner); err == nil || !strings.Contains(err.Error(), "base-branch mismatch") {
							t.Fatalf("concurrent retargeting not refused: %v", err)
						}
						assertRunStopped(t, m, "base-branch mismatch", "withdraw")
						pr["baseRefName"] = m.request.Target.Branch
						runs[0].Conclusion, runs[0].Attempt = "success", 2
					}
					return response
				}
			}
			if err := verify(overlapping); !observed || err == nil || !strings.Contains(err.Error(), outerError) {
				t.Fatalf("expected overlapping observation refusal: %v, observed=%v", err, observed)
			}
			if got := startEventCount(t, m.f.workspace); got != before+2 {
				t.Errorf("expected two independent stop receipts, got %d", got-before)
			}
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild with both stops: %#v", rebuilt)
			}
			if first == "CI" {
				assertRunStopped(t, m, "default branch CI", "fid merge clear")
			} else {
				assertRunStopped(t, m, "base-branch mismatch", "withdraw")
			}
			lifecycleResult(t, m.f.run("--json", "merge", "clear", "--actor", "human:mark", "--reason", "Investigated the failed CI"), "merge.clear")
			if err := verify(runner); err == nil || !strings.Contains(err.Error(), "base-branch mismatch") {
				t.Errorf("clearing CI erased the confirmed history violation: %v", err)
			}
			assertRunStopped(t, m, m.request.PR, "base-branch mismatch", "got trunk", "withdraw")
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild after clearing CI: %#v", rebuilt)
			}
			assertRunStopped(t, m, m.request.PR, "base-branch mismatch", "got trunk", "withdraw")
			if err := verify(runner); err == nil || !strings.Contains(err.Error(), "base-branch mismatch") {
				t.Fatalf("rebuild erased the confirmed history violation: %v", err)
			}
			if again := m.f.run("--json", "merge", "clear", "--actor", "human:mark", "--reason", "Try to clear history"); again.err == nil {
				t.Fatal("merge clear accepted the remaining history stop")
			}
		})
	}
}

// A merge into the correct target is only unaccounted relative to the
// captured receipts. Another permission check can validly send and observe
// that merge while the first exact PR read is in flight.
func TestPreApprovalRehearsalExactPRReadWithConcurrentMerge(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"pending receipt", "counted receipt"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			runner := m.runner(t)
			merged := practiceHistoryCommit(t, m, m.tree, "Merge permitted task", m.request.Base, m.request.Head)
			var attemptID string
			duringRead := func(ctx context.Context, args, env []string) github.Result {
				if attemptID == "" && len(args) == 7 && args[0] == "pr" && args[1] == "view" && strings.Contains(args[6], "isDraft") {
					attempt, err := mergework.RecordEpicTaskMerge(ctx, m.options, m.request, runner)
					if err != nil || attempt.ID == "" {
						t.Fatalf("concurrent merge permission: %+v, %v", attempt, err)
					}
					attemptID = attempt.ID
					m.mergedResponse(attempt)
					m.remote["pr"].(map[string]any)["mergeCommit"] = map[string]any{"oid": merged}
					m.remote["git/commits/"+merged] = map[string]any{"sha": merged, "tree": m.tree, "parents": []string{m.request.Base, m.request.Head}}
					m.remote["git/ref/heads/"+url.PathEscape(m.request.Target.Branch)] = practiceBranchRef(m.request.Target.Branch, merged)
					if state == "counted receipt" {
						observed, err := mergework.ObserveEpicMerge(ctx, m.options, attemptID, runner)
						if err != nil || !observed.InEpic {
							t.Fatalf("concurrent merge observation: %+v, %v", observed, err)
						}
					}
					// The worktree has not fetched the epic branch yet.
				}
				return runner(ctx, args, env)
			}
			before := startEventCount(t, m.f.workspace)
			attempt, err := mergework.RecordEpicTaskMerge(context.Background(), m.options, m.request, duringRead)
			if attemptID == "" || attempt.ID != "" || err == nil {
				t.Fatalf("competing permission granted: %+v, %v", attempt, err)
			}
			if state == "pending receipt" {
				observed, err := mergework.ObserveEpicMerge(context.Background(), m.options, attemptID, runner)
				if err != nil || !observed.InEpic {
					t.Fatalf("reconcile concurrent merge: %+v, %v", observed, err)
				}
			}
			identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/"+m.request.Target.Branch, merged)
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			if got := startEventCount(t, m.f.workspace); got != before+2 {
				t.Errorf("expected only the valid attempt and observation, got %d events", got-before)
			}
			if err := mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, runner); err != nil {
				t.Fatalf("accounted merge left the run stopped: %v", err)
			}
			assertRunCurrent(t, m)
		})
	}
}
