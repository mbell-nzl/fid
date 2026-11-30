package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestMergedDigestEffectiveWaiverLane(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, waived, want string
		rehandoff, edit    bool
	}{
		{"matching", "routine", "routine", false, false},
		{"unchanged handoff", "standard", "standard", true, false},
		{"stale", "standard", "assured", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, task := canonicalReviewFixtureWithLane(t, "assured")
			waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", tc.waived))
			finding := ""
			if tc.rehandoff {
				changed, _ := lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "changes", "human:courier", task), "review.record")
				finding = changed["round"].(map[string]any)["findings"].([]any)[0].(map[string]any)["id"].(string)
				prepareSecondReviewHandoff(t, f, task)
				if tc.edit {
					writeBackupTestFile(t, filepath.Join(f.workspace, "notes.md"), "Edited waived change\n")
					runGitForTest(t, f.workspace, "add", ".")
					runGitForTest(t, f.workspace, "commit", "-qm", "Edit the waived change")
				}
				reviewHandoffTask(t, f, "next-handoff", task)
			}
			if tc.want != "routine" {
				in := reviewInput()
				if finding != "" {
					in["dispositions"] = []any{disposition(finding, "resolved")}
				}
				lifecycleResult(t, recordReviewTask(t, f, in, "primary", "human:courier", task), "review.record")
			}
			if tc.want == "assured" {
				in := reviewInput()
				in["stream"] = "separate"
				in["reviewer"].(map[string]any)["session_id"] = "separate"
				lifecycleResult(t, recordReviewTask(t, f, in, "separate", "human:courier", task), "review.record")
				approveSuccess(t, approveForTest(f, task, task+"\n", true))
			}
			facts := doneFacts(t, f, task)
			green := facts.CI
			facts.CI = &github.CI{Commit: green.Commit, Runs: []github.WorkflowRun{}}
			assertJSONFailureCode(t, runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher").stderr, "task.done", "done-ci-waiting")
			assertMergedLane(t, f, task, tc.want, false)
			facts.CI = green
			done, _ := lifecycleResult(t, runDone(t, f, doneRunner(t, facts, nil), "--json", "done", task, "--actor", "agent:finisher"), "task.done")
			assertMergedLane(t, f, task, tc.want, true)
			hideWaivedCompletionObjects(t, f, done["completion"].(map[string]any))
			assertMergedLane(t, f, task, tc.want, true)
			if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
				t.Fatal(err)
			}
			assertMergedLane(t, f, task, tc.want, true)
		})
	}
}

func assertMergedLane(t *testing.T, f *statusFixture, task, lane string, done bool) {
	t.Helper()
	before := startEventCount(t, f.workspace)
	fields, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
	merged, ok := fields["merged"].([]any)
	if !ok || len(merged) != 1 {
		t.Fatalf("merged=%v, want one task", fields["merged"])
	}
	entry := merged[0].(map[string]any)
	if entry["id"] != task || entry["lane"] != lane || entry["done"] != done {
		t.Errorf("merged=%v, want %s lane=%s done=%t", entry, task, lane, done)
	}
	out := f.run("status")
	text := strings.Join(strings.Fields(out.stdout), " ")
	if out.err != nil || !strings.Contains(text, lane+" · PR #63 · merged") {
		t.Errorf("merged text missing effective lane %s: %#v", lane, out)
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("status wrote an Event")
	}
}
