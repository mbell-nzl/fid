package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/checkrun"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestEpicReportLateWaivedCheck(t *testing.T) {
	t.Parallel()
	for _, timing := range []string{"same-time", "next-file"} {
		t.Run(timing, func(t *testing.T) {
			t.Parallel()
			f, epic := epicReportFixture(t)
			path := filepath.Join(f.workspace, ".fid.toml")
			raw := strings.Replace(string(mustReadCommandFile(t, path)), "[lanes.standard]\nchecks = ['unit']", "[lanes.standard]\nchecks = ['lower']", 1)
			raw += "\n[checks.lower]\nrun=['true']\ntimeout='1m'\n"
			writeBackupTestFile(t, path, raw)
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
			task := epicReportTask(t, f, epic, "Complete with a lower-lane-only check")
			approveTestEpic(t, f, epic)
			hold := reportStart(t, f, epic, task)
			head := reportCommit(t, f, "AGENTS.md")
			lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "unit"), "check.execute")
			passed, _ := lifecycleResult(t, f.run("--json", "check", "lower", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "lower-pass"), "check.execute")
			passID := passed["checks"].([]any)[0].(map[string]any)["id"].(string)
			stamp := time.Now().UTC().Truncate(time.Second)
			options := checkrun.Options{WorkspaceRoot: gittest.ResolvedPath(t, f.workspace), MigrationsFS: fidmigrations.FS, HoldID: hold, Actor: "agent:builder", IdempotencyKey: "pending-lower", Names: []string{"lower"}, Clock: func() time.Time { return stamp }, Version: "test"}
			// Finish this check only after hand-off, waiver, review and done.
			options.Before = func(string) error {
				reviewHandoffTask(t, f, "handoff", task)
				waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", "standard"))
				lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
				done, _ := lifecycleResult(t, runDone(t, f, doneRunner(t, doneFacts(t, f, task), nil), "--json", "done", task, "--actor", "agent:finisher"), "task.done")
				var err error
				stamp, err = time.Parse(time.RFC3339, done["completion"].(map[string]any)["at"].(string))
				if err != nil {
					t.Fatal(err)
				}
				if timing == "next-file" {
					stamp = stamp.AddDate(0, 0, 1)
				}
				shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
				checks := shown["checks"].([]any)
				if len(checks) != 1 || checks[0].(map[string]any)["name"] != "lower" || checks[0].(map[string]any)["satisfied"] != true {
					t.Fatalf("fixture did not complete with a lower-lane-only pass: %v", checks)
				}
				return nil
			}
			response, err := checkrun.Run(context.Background(), options)
			if err == nil || len(response.Checks) != 1 || response.Checks[0].Counts || !strings.Contains(strings.Join(response.Checks[0].Reasons, ","), "ownership-lost") {
				t.Fatalf("expected a later non-counting ownership-lost result: %+v / %v", response, err)
			}
			late := response.Checks[0]
			report := readEpicReport(t, f, epic, "late-result")
			reportFact(t, report, "CHECKS BY COMMIT", task, "lower", passID, head, "passed", "receipt counts: true")
			reportFact(t, report, "CHECKS BY COMMIT", task, "lower", late.ID, head, late.Outcome, "receipt counts: false", "ownership-lost")
			if raw := mustJSON(t, report); strings.Contains(raw, "counting pass missing") {
				t.Fatalf("late check changed completed evidence: %s", raw)
			}
			if err := os.Remove(filepath.Join(config.LedgerDir(f.workspace), config.DatabaseFileName)); err != nil {
				t.Fatal(err)
			}
			before := snapshotWorkspace(t, f.workspace)
			replayed := readEpicReport(t, f, epic, "late-result")
			if !reflect.DeepEqual(report, replayed) || !reflect.DeepEqual(before, snapshotWorkspace(t, f.workspace)) {
				t.Fatalf("private replay changed completed check history or installed files: %v", replayed)
			}
		})
	}
}
