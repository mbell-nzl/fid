//go:build fid_epic_rehearsal

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The real loop prepares a conflicted merge, parks an interrupted repair
// and resumes that same work. Even taking the epic side verbatim needs
// two reviews, a judge and a separate pull request into the epic.
func TestPreApprovalRehearsalLoopResumesConflictingUpdate(t *testing.T) {
	t.Parallel()
	r := newEpicLoopRehearsal(t)
	f := r.ledger
	run := func(settings ...string) ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), filepath.Join(r.fixture.repository, "loops/loop.py"))
		cmd.Dir, cmd.Env = f.workspace, append(slices.Clone(r.env), settings...)
		return cmd.CombinedOutput()
	}
	out, err := run("STUB_ADVANCE_MAIN_CONFLICT=1", "STUB_INTERRUPT_REPAIR=1")
	if err == nil || !strings.Contains(string(out), "loop stopped:") {
		t.Fatalf("loop did not stop on the interrupted repair: %v\n%s", err, out)
	}
	rawRepair, readErr := os.ReadFile(filepath.Join(r.state, "repair-task"))
	if readErr != nil {
		for _, path := range agentStderrFiles(t, f.workspace) {
			t.Logf("%s:\n%s", path, mustReadCommandFile(t, path))
		}
		t.Fatalf("builder did not observe the prepared repair merge: %v\n%s", readErr, out)
	}
	repair := string(rawRepair)
	branch := strings.TrimSpace(identityGit(t, f.workspace, "branch", "--show-current"))
	base := strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-parse", "refs/heads/epic/"+r.fixture.epic))
	main := strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-parse", "refs/heads/trunk"))
	if !strings.HasPrefix(branch, "reset-"+repair+"-") || strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD")) != base ||
		strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "MERGE_HEAD")) != main {
		t.Fatalf("interrupted repair did not retain its branch and pinned merge")
	}
	if got := string(mustReadCommandFile(t, filepath.Join(f.workspace, r.fixture.second+".txt"))); got != "Partial resolution before interruption\n" {
		t.Fatalf("interrupted repair lost its work: %q", got)
	}
	shown, _ := lifecycleResult(t, f.run("--json", "show", repair), "issue.show")
	if shown["kept"] == nil || shown["working"] != nil || shown["handoff"] != nil {
		t.Fatalf("interrupted repair was not parked for resume: %v", shown)
	}
	out, err = run("STUB_ADVANCE_MAIN_CONFLICT=1", "LOOP_FID="+filepath.Join(r.state, "installed-fid"))
	if err != nil {
		for _, path := range agentStderrFiles(t, f.workspace) {
			t.Logf("%s:\n%s", path, mustReadCommandFile(t, path))
		}
		t.Fatalf("repair resume: %v\n%s", err, out)
	}
	assertEpicTaskState(t, f.workspace, repair, "in_epic")
	shown, _ = lifecycleResult(t, f.run("--json", "show", repair), "issue.show")
	receipt, ok := shown["epic_merge"].(map[string]any)
	if !ok {
		t.Fatalf("missing reviewed update receipt: %v", shown)
	}
	epic, _ := lifecycleResult(t, f.run("--json", "show", r.fixture.epic), "issue.show")
	if len(epic["plan"].([]any)) != 2 || len(epic["children"].([]any)) != 2 {
		t.Fatalf("repair changed the planned tasks: %v", epic)
	}
	permit := receipt["attempt"].(map[string]any)["permit"].(map[string]any)
	observed := receipt["observation"].(map[string]any)
	request := permit["request"].(map[string]any)
	head := request["head"].(string)
	if permit["update"].(map[string]any)["repair_id"] != repair || len(permit["review_ids"].([]any)) != 3 ||
		len(permit["check_ids"].([]any)) == 0 || observed["in_epic"] != true {
		t.Fatalf("reviewed repair receipt is incomplete: %v", receipt)
	}
	if got := strings.Fields(identityGit(t, r.fixture.remote, "show", "-s", "--format=%P", head)); !slices.Equal(got, []string{base, main}) {
		t.Fatalf("repair head parents = %v, want %s %s", got, base, main)
	}
	if got := strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-parse", head+"^{tree}")); got != strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-parse", base+"^{tree}")) {
		t.Fatal("fixture did not resolve to the epic's original tree")
	}
	if got := strings.TrimSpace(identityGit(t, r.fixture.remote, "rev-parse", "refs/heads/trunk")); got != main {
		t.Fatal("repair changed main")
	}
	var roles []string
	var merges int
	for _, line := range strings.Split(strings.TrimSpace(string(mustReadCommandFile(t, filepath.Join(r.state, "calls.jsonl")))), "\n") {
		var row struct{ Kind, Task, Role, Branch string }
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if row.Task == repair {
			switch row.Kind {
			case "agent":
				roles = append(roles, row.Role)
			case "merge":
				merges++
				if row.Branch != "epic/"+r.fixture.epic {
					t.Fatalf("repair merged into %s", row.Branch)
				}
			}
		}
	}
	if !slices.Equal(roles, []string{"builder", "builder", "primary", "separate", "judge"}) || merges != 1 {
		t.Fatalf("repair sessions and merges = %v, %d", roles, merges)
	}
}

// A confirmed failure on the clean proposal may not recur on a retry.
// The repair then retains the prepared merge with all its Assured gates.
func TestPreApprovalRehearsalLoopRetriesUneditedUpdate(t *testing.T) {
	t.Parallel()
	r := newEpicLoopRehearsal(t)
	f := r.ledger
	cmd := exec.CommandContext(t.Context(), filepath.Join(r.fixture.repository, "loops/loop.py"))
	cmd.Dir, cmd.Env = f.workspace, append(r.env, "STUB_ADVANCE_MAIN=1", "STUB_FAIL_CLEAN_UPDATE=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		for _, path := range agentStderrFiles(t, f.workspace) {
			t.Logf("%s:\n%s", path, mustReadCommandFile(t, path))
		}
		t.Fatalf("loop retry of clean update: %v\n%s", err, out)
	}
	repair := string(mustReadCommandFile(t, filepath.Join(r.state, "repair-task")))
	assertEpicTaskState(t, f.workspace, repair, "in_epic")
	shown, _ := lifecycleResult(t, f.run("--json", "show", repair), "issue.show")
	receipt := shown["epic_merge"].(map[string]any)
	permit := receipt["attempt"].(map[string]any)["permit"].(map[string]any)
	update := permit["update"].(map[string]any)
	if update["repair_id"] != repair || len(permit["review_ids"].([]any)) != 3 ||
		len(permit["check_ids"].([]any)) == 0 || permit["repair_paths"] != nil ||
		permit["tree"] != update["tree"] || permit["binding"].(map[string]any)["algorithm"] != "epic-repair-commits-v1" {
		t.Fatalf("retry did not use the exact unedited tree and all Assured gates: %v", receipt)
	}
	if reason := update["reason"].(string); !strings.Contains(reason, "/actions/runs/103/job/13002") || !strings.Contains(reason, "(attempt 1)") {
		t.Fatalf("repair lacks confirmed failure identity: %s", reason)
	}
	var cleanPR map[string]any
	if err := json.Unmarshal(mustReadCommandFile(t, filepath.Join(r.state, "pr-3.json")), &cleanPR); err != nil {
		t.Fatal(err)
	}
	if cleanPR["state"] != "CLOSED" || cleanPR["mergeCommit"] != nil {
		t.Fatalf("the failed clean PR was not closed without merging: %v", cleanPR)
	}
	var roles []string
	var merges int
	for _, line := range strings.Split(strings.TrimSpace(string(mustReadCommandFile(t, filepath.Join(r.state, "calls.jsonl")))), "\n") {
		var row struct{ Kind, Task, Role, Branch string }
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if row.Task == repair {
			switch row.Kind {
			case "agent":
				roles = append(roles, row.Role)
			case "merge":
				merges++
				if row.Branch != "epic/"+r.fixture.epic {
					t.Fatalf("repair merged into %s", row.Branch)
				}
			}
		} else if row.Kind == "merge" && row.Task == r.fixture.epic {
			t.Fatal("failed clean update was sent for merge")
		}
	}
	if !slices.Equal(roles, []string{"builder", "primary", "separate", "judge"}) || merges != 1 {
		t.Fatalf("retry sessions and merges = %v, %d", roles, merges)
	}
}
