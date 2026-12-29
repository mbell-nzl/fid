//go:build fid_epic_rehearsal

package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/checkrun"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalStopBetweenChecks(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"paused", "withdrawn", "replaced"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			appendPolicy(t, f.workspace, "\n[checks.first]\nrun = ['/bin/true']\ntimeout = '1m'\n[checks.second]\nrun = ['/bin/false']\ntimeout = '1m'\n")
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
			run := approveWithdrawalTestRun(t, f, epic)
			hold := reportStart(t, f, epic, task)
			reportCommit(t, f, "notes.md")
			branch := "epic/" + epic
			var started []string
			response, err := checkrun.Run(context.Background(), checkrun.Options{
				WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, HoldID: hold,
				Actor: "agent:builder", IdempotencyKey: "between-checks", Names: []string{"first", "second"}, Clock: f.clock,
				Before: func(name string) error {
					started = append(started, name)
					return nil
				},
				After: func(record checkrecord.Record) error {
					if record.Start.Name != "first" || record.Result.Outcome != "passed" || !record.Result.Counts {
						t.Fatalf("unexpected check receipt: %+v", record)
					}
					if state == "paused" {
						addPlanCriterion(t, f, task, "Changed during checking", 1)
					} else {
						lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop between checks"), "epic.withdraw")
						if state == "replaced" {
							replacement := approveWithdrawalTestRun(t, f, epic)
							if replacement["id"] == run["id"] {
								t.Fatal("replacement reused the run identity")
							}
							addPlanCriterion(t, f, task, "Pause the replacement run", 1)
						}
					}
					return nil
				},
			})
			var refused *checkrecord.Refusal
			if !errors.As(err, &refused) {
				t.Fatalf("stopped request refusal = %v, want recorded refusal for %s", err, task)
			}
			if state == "replaced" {
				if refused.Code != "internal-error" || !strings.Contains(refused.Message, "task target changed during checks") {
					t.Fatalf("a replacement run's refusal was recorded against the old run: %+v", refused)
				}
			} else if refused.Code != "transition-not-permitted" || refused.TaskID != task ||
				!strings.Contains(refused.Message, branch) || !strings.Contains(refused.Message, state) {
				t.Fatalf("stopped request refusal = %v, want %s run refusal for %s", err, state, task)
			}
			if !response.Complete || response.Target == nil || response.Target.RunID != run["id"] || response.Target.Branch != branch ||
				len(response.CheckIDs) != 1 || len(response.Checks) != 1 || response.Checks[0].Name != "first" ||
				!slices.Equal(response.NotStarted, []string{"second"}) || !slices.Equal(started, []string{"first"}) {
				t.Fatalf("stopped response = %+v, started %v", response, started)
			}
			args := []string{"--json", "check", "first", "second", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "between-checks"}
			before := startEventCount(t, f.workspace)
			retry := f.run(args...)
			assertStoppedCheckRetry(t, retry, task, refused)
			if rebuilt := f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			again := f.run(args...)
			assertStoppedCheckRetry(t, again, task, refused)
			if again.stderr != retry.stderr || startEventCount(t, f.workspace) != before {
				t.Fatalf("rebuild changed stopped request retry: %#v, %#v", retry, again)
			}
			if state != "replaced" {
				assertStoppedCheckRecovered(t, f, args, task, refused)
				assertStoppedCheckRejectsAlteredRefusal(t, f.workspace)
			}
		})
	}
}

func assertStoppedCheckRetry(t *testing.T, retry commandExecutionResult, task string, refused *checkrecord.Refusal) {
	t.Helper()
	assertJSONFailureCode(t, retry.stderr, "check.execute", refused.Code)
	failure := decodeCommandJSONStructure(t, retry.stderr).(map[string]any)["error"].(map[string]any)
	if refused.Code == "internal-error" {
		if retry.err == nil || failure["category"] != "internal" || failure["message"] != refused.Message || failure["subject"] != nil {
			t.Fatalf("changed target retry = %#v", retry)
		}
		return
	}
	details := map[string]any{"from_state": "in_progress", "to_state": "in_progress", "unsatisfied": []any{"epic-run-current"}}
	if retry.err == nil || failure["category"] != "precondition" || failure["message"] != refused.Message ||
		!sameJSONMap(failure["subject"].(map[string]any), map[string]any{"type": "issue", "id": task}) ||
		!reflect.DeepEqual(failure["details"], details) {
		t.Fatalf("stopped check retry = %#v", retry)
	}
}

// The archived journal must restore the refusal without consulting current
// branch policy, Git objects or run permission on the retry.
func assertStoppedCheckRecovered(t *testing.T, f *statusFixture, args []string, task string, refused *checkrecord.Refusal) {
	t.Helper()
	archive := filepath.Join(t.TempDir(), "stopped-request.zip")
	lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
	imported := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported, "--json", "export", "import", archive, "--repository", imported, "--idempotency-key", "import-stopped"), "export.import")
	backup := newBackupFixture(t)
	backup.setTarget(backup.target)
	decodeBackupSuccess(t, backup.backup(f.workspace, "--json"))
	project, err := config.ReadProjectIdentity(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	restored := backup.restoreWorkspace(project)
	decodeRestoreSuccess(t, backup.restore(restored, "--json"))
	for _, root := range []string{imported, restored} {
		before := startEventCount(t, root)
		assertStoppedCheckRetry(t, executeCommandForTest(root, args...), task, refused)
		if startEventCount(t, root) != before {
			t.Fatal("recovered stopped request wrote another event")
		}
	}
}

func assertStoppedCheckRejectsAlteredRefusal(t *testing.T, root string) {
	t.Helper()
	for _, path := range mustJournalPaths(t, root) {
		original := mustReadCommandFile(t, path)
		lines := splitJournalLines(original)
		for i, line := range lines {
			var event journal.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			if event.EventType != "check.stopped" {
				continue
			}
			for _, tc := range []struct {
				name string
				want string
				edit func(*checkrecord.Response)
			}{
				{"wrong-task", "stopped check run refusal differs from its task or target", func(r *checkrecord.Response) { r.Failure.TaskID = "FID-abcdef" }},
				{"wrong-run", "check retry response differs from recorded target", func(r *checkrecord.Response) { r.Target.RunID = "EPR-abcdef" }},
				{"wrong-branch", "stopped check run refusal differs from its task or target", func(r *checkrecord.Response) {
					r.Failure.Message = r.TaskID + " targets epic/FID-abcdef: epic run is withdrawn"
				}},
				{"wrong-state", "stopped check run refusal differs from its task precondition", func(r *checkrecord.Response) { r.Failure.Details["from_state"] = "todo" }},
				{"wrong-precondition", "stopped check run refusal differs from its task precondition", func(r *checkrecord.Response) { r.Failure.Details["unsatisfied"] = []string{"task-in-progress"} }},
			} {
				t.Run(tc.name, func(t *testing.T) { //nolint:paralleltest // mutates this fixture's journal temporarily
					var changed journal.Event
					if err := json.Unmarshal([]byte(line), &changed); err != nil {
						t.Fatal(err)
					}
					// Alter both recorded response copies, so comparison of
					// the copies alone cannot catch a mismatched refusal.
					for _, effect := range changed.Effects {
						for _, column := range []string{"response_json", "result_json"} {
							if raw, ok := effect.Values[column].(string); ok {
								var response checkrecord.Response
								if err := json.Unmarshal([]byte(raw), &response); err != nil {
									t.Fatal(err)
								}
								tc.edit(&response)
								effect.Values[column] = mergeAdmissionJSON(t, response)
							}
						}
					}
					mutated := slices.Clone(lines)
					mutated[i] = mergeAdmissionJSON(t, changed)
					writeBackupTestFile(t, path, strings.Join(mutated, "\n")+"\n")
					_, err := journal.RebuildWorkspace(root, fidmigrations.FS)
					writeBackupTestFile(t, path, string(original))
					if err == nil || !strings.Contains(err.Error(), tc.want) {
						t.Fatalf("replay admitted altered stopped refusal: %v", err)
					}
				})
			}
			return
		}
	}
	t.Fatal("missing check.stopped event")
}
