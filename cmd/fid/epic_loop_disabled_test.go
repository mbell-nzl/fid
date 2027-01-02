//go:build !fid_epic_rehearsal

package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreApprovalDisabledLoopCommands(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	input := filepath.Join(t.TempDir(), "page.json")
	raw, err := json.Marshal(map[string]any{"binding": map[string]any{
		"epic_id": epic, "run_id": "EPR-test", "approval_id": "EPR-test", "head": strings.Repeat("a", 40),
		"base": strings.Repeat("b", 40), "tree": strings.Repeat("c", 40)}, "rollback": "Revert the epic"})
	if err != nil {
		t.Fatal(err)
	}
	writeBackupTestFile(t, input, string(raw))
	for _, args := range [][]string{
		{"merge", "epic-update", epic, "EPR-test", "--actor", "agent:loop"},
		{"merge", "epic-landing", epic, "EPR-test", "--actor", "agent:loop"},
		{"merge", "epic-landing", epic, "EPR-test", "--actor", "agent:loop", "--review-input", input},
		{"merge", "epic-record", epic, "--actor", "agent:loop", "--handoff", "", "--head", strings.Repeat("a", 40), "--base", strings.Repeat("b", 40), "--pr", "https://github.com/example/practice/pull/1", "--run-id", "EPR-test", "--branch", "epic/" + epic},
		{"merge", "epic-verify", epic, "EPR-test", "--actor", "agent:loop"},
		{"merge", "epic-record", task, "--actor", "agent:loop", "--handoff", "HOF-test", "--head", strings.Repeat("a", 40), "--base", strings.Repeat("b", 40), "--pr", "https://github.com/example/practice/pull/1", "--run-id", "EPR-test", "--branch", "epic/" + epic},
		{"merge", "epic-observe", task, "EMA-test", "--actor", "agent:loop"},
	} {
		before := startEventCount(t, f.workspace)
		got := f.run(append([]string{"--json"}, args...)...)
		if got.err == nil || !strings.Contains(got.stderr, "disabled in this build") || startEventCount(t, f.workspace) != before {
			t.Fatalf("%v did not refuse disabled epic permission: %+v", args, got)
		}
	}
}
