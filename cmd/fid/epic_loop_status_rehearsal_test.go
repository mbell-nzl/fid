//go:build fid_epic_rehearsal

package main

import "testing"

func TestPreApprovalRehearsalLoopRunStatus(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
	if status["epic_run"] != nil {
		t.Fatalf("ordinary status reports a run: %v", status["epic_run"])
	}
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approve: %+v", approved)
	}
	record := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)
	for _, state := range []string{"current", "paused"} {
		if state == "paused" {
			addPlanCriterion(t, f, task, "Changed criterion", 1)
		}
		status, _ = lifecycleResult(t, f.run("--json", "status"), "project.status")
		got, ok := status["epic_run"].(map[string]any)
		if !ok || got["id"] != record["id"] || got["epic_id"] != epic || got["branch"] != "epic/"+epic || got["repository"] != "example/practice" || got["state"] != state {
			t.Fatalf("loop cannot identify %s run: %v", state, status)
		}
		base := got["base"].(map[string]any)
		if base["ref"] != "origin/trunk" || base["commit"] != record["base"].(map[string]any)["commit"] {
			t.Fatalf("loop cannot identify approved starting point: %v", got)
		}
	}
	lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop"), "epic.withdraw")
	status, _ = lifecycleResult(t, f.run("--json", "status"), "project.status")
	if status["epic_run"] != nil {
		t.Fatalf("withdrawn run reported as open: %v", status["epic_run"])
	}
}
