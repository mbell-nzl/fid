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

// The first command is refused as if it could not acquire the writer lock.
// Change the real throwaway ledger before the actual loop retry. The second
// invocation runs the real CLI and must refuse, without another event.
func TestPreApprovalRehearsalLoopCIRetryAfterRunStops(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	binary := filepath.Join(bin, "fid")
	build := exec.CommandContext(t.Context(), "go", "build", "-tags", "fid_epic_rehearsal", "-o", binary, "./cmd/fid")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build test executable: %v\n%s", err, out)
	}
	writeDoneExecutable(t, filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 1\n"))
	for _, change := range []string{"HOLD", "withdrawn"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, false)
			handoff := commandResultFields(t, m.f, "show", m.task)["handoff"].(map[string]any)
			args := ciFailureArgs(m.task, handoff, "agent:loop", "quality", "1", "https://github.com/example/practice/actions/runs/123/job/456")
			wantState := "in_review"
			mutation := []string{"--json", "epic", "withdraw", m.epic, "--actor", "human:mark", "--reason", "Stop before retry"}
			if change == "HOLD" {
				wantState = "in_progress"
				input := judgeInput("HOLD")
				delete(input, "lane_raise")
				path := filepath.Join(t.TempDir(), "judge.json")
				if err := os.WriteFile(path, []byte(mergeAdmissionJSON(t, input)), 0o600); err != nil {
					t.Fatal(err)
				}
				mutation = []string{"--json", "review", "record", m.task, "--input", path, "--actor", "agent:sol-judge", "--idempotency-key", "judge-during-retry"}
			}
			argsJSON, err := json.Marshal(args)
			if err != nil {
				t.Fatal(err)
			}
			mutationJSON, err := json.Marshal(mutation)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), "python3", "-B", "-c", ciRetryProbe, filepath.Join(root, "loops"), string(argsJSON), string(mutationJSON), change)
			cmd.Dir = m.f.workspace
			cmd.Env = append(slices.DeleteFunc(os.Environ(), func(entry string) bool {
				return strings.HasPrefix(entry, "LOOP_") || strings.HasPrefix(entry, "STUB_")
			}), "LOOP_FID="+binary, "XDG_CONFIG_HOME="+m.f.configHome, "HOME="+m.f.home,
				"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "GIT_ALLOW_PROTOCOL=file")
			before := startEventCount(t, m.f.workspace)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("loop retry: %v\n%s", err, out)
			}
			if startEventCount(t, m.f.workspace) != before+1 {
				t.Fatal("the retry should record only the intervening decision")
			}
			assertEpicTaskState(t, m.f.workspace, m.task, wantState)
		})
	}
}

const ciRetryProbe = `
import json, os, subprocess, sys
from unittest.mock import patch
sys.path.insert(0, sys.argv[1])
import loop
args, mutation, change = json.loads(sys.argv[2]), json.loads(sys.argv[3]), sys.argv[4]
real_run = subprocess.run
binary = os.environ["LOOP_FID"]
seen = []
def refused_once(command, **kwargs):
    assert command == [binary, *args], command
    seen.append(command)
    if len(seen) == 1:
        changed = real_run([binary, *mutation], capture_output=True, text=True)
        assert changed.returncode == 0, changed
        error = {"contract_version":"fid-cli.v2", "operation":"rework.ci-failure", "ok":False,
                 "error":{"code":"lock-unavailable", "retryable":True}}
        return subprocess.CompletedProcess(command, 1, "", json.dumps(error))
    return real_run(command, **kwargs)
with patch.object(loop.sp, "run", side_effect=refused_once), patch.object(loop.time, "sleep"):
    try:
        loop.fid(os.getcwd(), *args[1:])
    except loop.FidFailure as error:
        assert error.code == "transition-not-permitted" and not error.retryable, error
        assert change in str(error), error
    else:
        raise AssertionError("retry admitted CI return after " + change)
assert len(seen) == 2, seen
`
