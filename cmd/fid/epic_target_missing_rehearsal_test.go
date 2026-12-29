//go:build fid_epic_rehearsal

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalRejectsNewMissingTargets(t *testing.T) {
	t.Parallel()
	for _, named := range []bool{false, true} {
		name := "empty-check"
		if named {
			name = "named-check"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			if named {
				path := filepath.Join(f.workspace, ".fid.toml")
				original, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				writeBackupTestFile(t, path, strings.ReplaceAll(string(original), "checks = []", "checks = ['probe']")+"\n[checks.probe]\nrun = ['true']\ntimeout = '1m'\n")
				identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
			}
			approveTestEpic(t, f, epic)
			run := approveWithdrawalTestRun(t, f, epic)
			hold := claimReportTask(t, f, epic, task)
			lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
			head := reportCommit(t, f, "notes.md")
			lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
			branch := "epic/" + epic
			facts := doneeval.GitHubFacts{PR: &github.PullRequest{Number: 63, URL: "https://github.com/example/practice/pull/63", State: "OPEN", HeadSHA: head, BaseSHA: run["base"].(map[string]any)["commit"].(string), BaseRef: branch}}
			lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "handoff", "--pr", facts.PR.URL), "task.handoff")
			families := []string{"task.run-bound", "task.started", "task.handed-off", "check.completed"}
			if named {
				families[3] = "check.started"
			}
			for _, family := range families {
				assertReplayRejectsMissingRunTarget(t, f.workspace, family, branch)
			}
		})
	}
}

func assertReplayRejectsMissingRunTarget(t *testing.T, root, family, branch string) {
	t.Helper()
	for _, path := range mustJournalPaths(t, root) {
		original := mustReadCommandFile(t, path)
		lines := splitJournalLines(original)
		for i, line := range lines {
			var event journal.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			if event.EventType != family {
				continue
			}
			for _, effect := range event.Effects {
				for _, column := range []string{"result_json", "record_json", "start_json", "response_json"} {
					if raw, ok := effect.Values[column].(string); ok {
						var receipt map[string]any
						if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
							t.Fatal(err)
						}
						delete(receipt, "target")
						if fields, ok := receipt["fields"].(map[string]any); ok {
							delete(fields, "target")
						}
						effect.Values[column] = mergeAdmissionJSON(t, receipt)
					}
				}
			}
			lines[i] = mergeAdmissionJSON(t, event)
			writeBackupTestFile(t, path, strings.Join(lines, "\n")+"\n")
			_, err := journal.RebuildWorkspace(root, fidmigrations.FS)
			writeBackupTestFile(t, path, string(original))
			if err == nil || !strings.Contains(err.Error(), "must target "+branch) {
				t.Errorf("replay of new %s without target must be refused naming %s: %v", family, branch, err)
			}
			return
		}
	}
	t.Fatalf("missing %s event", family)
}
