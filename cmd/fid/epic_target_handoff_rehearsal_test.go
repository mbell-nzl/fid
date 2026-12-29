//go:build fid_epic_rehearsal

package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
)

func assertExpiredRunHandoffRefused(t *testing.T, f *statusFixture, args []string) {
	t.Helper()
	expired := *f
	later := f.clock().Add(2 * time.Hour)
	expired.clock = func() time.Time { return later }
	before := startEventCount(t, f.workspace)
	refused := runEpicTargetHandoff(t, &expired, func(context.Context, []string, []string) github.Result {
		t.Fatal("expired hold contacted GitHub")
		return github.Result{}
	}, args...)
	if refused.err == nil || !strings.Contains(refused.stderr, `"reason":"expired"`) || startEventCount(t, f.workspace) != before {
		t.Fatalf("expired hand-off = %#v, want expired hold refusal and no event", refused)
	}
	assertJSONFailureCode(t, refused.stderr, "task.handoff", "hold-not-current")
}

func TestPreApprovalRehearsalHandoffRejectsMisCasedTarget(t *testing.T) {
	t.Parallel()
	for _, field := range []struct{ canonical, wrong string }{{"branch", "Branch"}, {"run_id", "RUN_ID"}} {
		t.Run(field.wrong, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if approved.err != nil {
				t.Fatalf("pre-approval: %#v", approved)
			}
			run := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)
			hold := reportStart(t, f, epic, task)
			head := reportCommit(t, f, "notes.md")
			pr := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: run["base"].(map[string]any)["commit"].(string), BaseRef: "epic/" + epic}}
			args := []string{"handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", pr.PR.URL}
			lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, pr, nil), append([]string{"--json"}, args...)...), "task.handoff")
			if rebuilt := f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			retry := func(args ...string) commandExecutionResult {
				return runEpicTargetHandoff(t, f, func(context.Context, []string, []string) github.Result {
					t.Fatal("hand-off retry contacted GitHub")
					return github.Result{}
				}, args...)
			}
			if got := retry(args...); got.err != nil || !strings.Contains(got.stdout, "target") || !strings.Contains(got.stdout, "epic/"+epic) {
				t.Fatalf("canonical text hand-off retry: %#v", got)
			}
			mutateStoredRetry(t, f, "handoff", func(result map[string]any) {
				target := result["fields"].(map[string]any)["target"].(map[string]any)
				target[field.wrong] = target[field.canonical]
				delete(target, field.canonical)
			})
			before := startEventCount(t, f.workspace)
			for _, mode := range [][]string{args, append([]string{"--json"}, args...)} {
				assertMalformedHandoffRetryRefused(t, retry, mode)
			}
			if before != startEventCount(t, f.workspace) {
				t.Fatal("malformed hand-off retry wrote an event")
			}
		})
	}
}

func assertMalformedHandoffRetryRefused(t *testing.T, retry func(...string) commandExecutionResult, args []string) {
	t.Helper()
	defer func() {
		if caught := recover(); caught != nil {
			t.Errorf("malformed hand-off retry panicked: %v", caught)
		}
	}()
	got := retry(args...)
	if got.err == nil || got.stdout != "" || !strings.Contains(got.stderr, "invalid hand-off response target") {
		t.Errorf("malformed hand-off retry accepted: %#v", got)
	}
}
