package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestCompletedMergeAttributionRefinesAfterDone(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ outcome, attribution, text string }{
		{"merged", "automatic", "merged automatically"},
		{"refused", "manual", "merged manually"},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			t.Parallel()
			f, task, h := automaticFixture(t)
			conn, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			handoff, err := reviewrecord.LatestHandoff(conn, task)
			_ = conn.Close()
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "stdout.jsonl")
			raw := `{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":40,"cache_write_input_tokens":0,"output_tokens":20,"reasoning_output_tokens":0}}`
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			lifecycleResult(t, f.run("--json", "usage", "record", "--hold", handoff.HoldID, "--actor", "agent:builder", "--tool", "codex", "--tool-output", path, "--idempotency-key", "usage"), "usage.record")
			id := recordAutomaticIntent(t, f, task, h)
			facts := doneFacts(t, f, task)
			lifecycleResult(t, runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher"), "task.done")

			assertViews := func(want, text string) {
				t.Helper()
				shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
				m := shown["completion"].(map[string]any)["merge_observation"].(map[string]any)
				report, _ := lifecycleResult(t, f.run("--json", "usage", "report"), "usage.report")
				tasks := report["tasks"].([]any)
				if len(tasks) != 1 || m["attribution"] != want || tasks[0].(map[string]any)["attribution"] != want || tasks[0].(map[string]any)["automatic"] != (want == "automatic") {
					t.Fatalf("completed merge=%v, usage=%v", m, tasks)
				}
				for _, args := range [][]string{{"show", task}, {"usage", "report"}, {"status"}} {
					got := f.run(args...)
					if got.err != nil || !strings.Contains(strings.Join(strings.Fields(got.stdout), " "), text) {
						t.Fatalf("%v: %+v", args, got)
					}
				}
			}
			assertViews("unclear", "merged (attribution unclear)")
			before := f.run("sql", "SELECT record_json FROM merge_observations")
			args := []string{"--json", "merge", "finish", id, "--outcome", tc.outcome, "--actor", "agent:loop"}
			if tc.outcome == "merged" {
				args = append(args, "--merge-commit", facts.PR.MergeCommit)
			}
			lifecycleResult(t, f.run(args...), "merge.finish")
			after := f.run("sql", "SELECT record_json FROM merge_observations")
			if before.err != nil || after.err != nil || before.stdout != after.stdout {
				t.Fatal("ending rewrote the immutable observation")
			}
			assertViews(tc.attribution, tc.text)
			runFIDCommand(t, f.workspace, "rebuild")
			assertViews(tc.attribution, tc.text)
		})
	}
}

// Finishing an attempt while done is verifying GitHub changes the attribution,
// not the immutable merge facts that done checks for staleness.
func TestDoneReobservesWhenAttemptEndsDuringGitHubRead(t *testing.T) {
	t.Parallel()
	f, task, h := automaticFixture(t)
	intent := recordAutomaticIntent(t, f, task, h)
	facts := doneFacts(t, f, task)
	pending := facts
	pending.CI = ptrV8CI(completedCI(*facts.PR))
	pending.CI.Runs = pending.CI.Runs[:0]
	got := runDone(t, f, doneRunner(t, pending, nil), "--json", "done", task, "--actor", "agent:finisher")
	assertJSONFailureCode(t, got.stderr, "task.done", "done-ci-waiting")
	complete := runDone(t, f, doneRunner(t, facts, func() {
		lifecycleResult(t, f.run("--json", "merge", "finish", intent, "--outcome", "merged", "--merge-commit", facts.PR.MergeCommit, "--actor", "agent:loop"), "merge.finish")
	}), "--json", "done", task, "--actor", "agent:finisher")
	lifecycleResult(t, complete, "task.done")
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	m := shown["completion"].(map[string]any)["merge_observation"].(map[string]any)
	if m["attribution"] != "automatic" || m["intent_id"] != intent {
		t.Fatalf("completion attribution=%v", m)
	}
}
