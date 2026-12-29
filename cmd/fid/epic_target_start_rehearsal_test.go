//go:build fid_epic_rehearsal

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalStartRejectsMisCasedTarget(t *testing.T) {
	t.Parallel()
	for _, field := range []struct{ canonical, wrong string }{{"branch", "Branch"}, {"run_id", "RUN_ID"}} {
		t.Run(field.wrong, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if approved.err != nil {
				t.Fatalf("pre-approval: %#v", approved)
			}
			hold := reportStart(t, f, epic, task)
			args := []string{"start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"}
			if rebuilt := f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			if retry := f.run(args...); retry.err != nil || !strings.Contains(retry.stdout, "target epic/"+epic) {
				t.Fatalf("canonical text start retry = %#v", retry)
			}
			mutate := func(result map[string]any) {
				target := result["fields"].(map[string]any)["target"].(map[string]any)
				target[field.wrong] = target[field.canonical]
				delete(target, field.canonical)
			}
			mutateStoredRetry(t, f, "start", mutate)
			assertMalformedRetryRefused(t, f, args, "invalid epic target")
			assertMalformedRetryRefused(t, f, append([]string{"--json"}, args...), "invalid epic target")
			for _, path := range mustJournalPaths(t, f.workspace) {
				lines := splitJournalLines(mustReadCommandFile(t, path))
				for i, line := range lines {
					var event journal.Event
					if err := json.Unmarshal([]byte(line), &event); err != nil {
						t.Fatal(err)
					}
					if event.EventType != "task.started" {
						continue
					}
					receipt := event.Effects[len(event.Effects)-1]
					var result map[string]any
					if err := json.Unmarshal([]byte(receipt.Values["result_json"].(string)), &result); err != nil {
						t.Fatal(err)
					}
					mutate(result)
					receipt.Values["result_json"] = mergeAdmissionJSON(t, result)
					lines[i] = mergeAdmissionJSON(t, event)
					writeBackupTestFile(t, path, strings.Join(lines, "\n")+"\n")
					if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err == nil || !strings.Contains(err.Error(), "invalid epic target") {
						t.Fatalf("rebuild accepted mis-cased task start target: %v", err)
					}
					return
				}
			}
			t.Fatal("task started event missing")
		})
	}
}
