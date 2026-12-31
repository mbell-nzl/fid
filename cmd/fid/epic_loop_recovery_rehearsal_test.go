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

func TestPreApprovalRehearsalLoopRestartRequiresAcceptanceForRecovery(t *testing.T) {
	t.Parallel()
	r := newEpicLoopRehearsal(t)
	f, task := r.ledger, r.fixture.first
	run := func(settings ...string) ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), "python3", filepath.Join(r.fixture.repository, "loops/loop.py"))
		cmd.Dir, cmd.Env = f.workspace, append(slices.Clone(r.env), settings...)
		return cmd.CombinedOutput()
	}
	out, err := run("STUB_STOP_EPIC_OBSERVE=1")
	if err == nil || !strings.Contains(string(out), "fixture stopped before epic merge observation") {
		t.Fatalf("first invocation did not stop after sending the merge: %v\n%s", err, out)
	}
	assertEpicTaskState(t, f.workspace, task, "in_review")
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	receipt := shown["epic_merge"].(map[string]any)
	if receipt["observation"] != nil {
		t.Fatalf("expected pending attempt: %v", receipt)
	}

	// The missing record permits an executable in a stable external location
	// for ordinary projects. This wrapper has never been accepted.
	installed := filepath.Join(r.state, "installed-fid")
	unaccepted := filepath.Join(r.state, "unaccepted-fid")
	writeDoneExecutable(t, unaccepted, []byte("#!/bin/sh\nexec "+shellLiteral(installed)+" \"$@\"\n"))
	record := filepath.Join(f.configHome, "fid/accepted-build.json")
	calls := filepath.Join(r.state, "calls.jsonl")
	assertRefused := func(state string) {
		t.Helper()
		if err := os.Remove(record); err != nil {
			t.Fatal(err)
		}
		before := string(mustReadCommandFile(t, calls))
		events := startEventCount(t, f.workspace)
		out, err := run("LOOP_FID=" + unaccepted)
		if err == nil || !strings.Contains(string(out), "requires an accepted fid executable") {
			t.Errorf("%s restart did not refuse missing installation evidence: %v\n%s", state, err, out)
		}
		after := strings.TrimPrefix(string(mustReadCommandFile(t, calls)), before)
		var row struct {
			Kind string
			Args []string
		}
		if err := json.Unmarshal([]byte(after), &row); err != nil || row.Kind != "fid" || !slices.Equal(row.Args, []string{"--json", "status"}) {
			t.Errorf("%s restart ran commands beyond the status probe: %s", state, after)
		}
		if startEventCount(t, f.workspace) != events {
			t.Errorf("%s restart changed the ledger", state)
		}
		assertEpicTaskState(t, f.workspace, task, "in_review")
		writeBackupTestFile(t, record, r.acceptance)
	}
	assertRefused("open run")
	lifecycleResult(t, f.run("--json", "epic", "withdraw", r.fixture.epic, "--actor", "human:mark", "--reason", "Stop after send"), "epic.withdraw")
	assertRefused("withdrawn run")

	before := string(mustReadCommandFile(t, calls))
	out, err = run("LOOP_FID=" + installed)
	if err != nil || !strings.Contains(string(out), "reconciled") {
		t.Fatalf("accepted restart did not reconcile the withdrawn attempt: %v\n%s", err, out)
	}
	assertEpicTaskState(t, f.workspace, task, "in_epic")
	status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
	if latest := status["backup"].(map[string]any)["latest"].(map[string]any); latest["outcome"] != "pushed" {
		t.Fatalf("accepted recovery was not backed up: %v", latest)
	}
	after := strings.TrimPrefix(string(mustReadCommandFile(t, calls)), before)
	observed, backedUp := 0, 0
	for _, line := range strings.Split(strings.TrimSpace(after), "\n") {
		var row struct {
			Kind string
			Args []string
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		switch row.Kind {
		case "merge", "forbidden":
			t.Fatalf("accepted recovery resent the merge or invoked an unaccepted executable: %s", line)
		case "fid":
			if len(row.Args) >= 3 && slices.Equal(row.Args[:3], []string{"--json", "merge", "epic-observe"}) {
				observed++
			}
			if slices.Equal(row.Args, []string{"--json", "backup"}) {
				backedUp++
			}
		}
	}
	if observed != 1 || backedUp != 1 {
		t.Fatalf("accepted restart observed %d times and backed up %d times, want one each", observed, backedUp)
	}
}

func TestPreApprovalRehearsalLoopRestartSkipsWithdrawnCIFailure(t *testing.T) {
	t.Parallel()
	r := newEpicLoopRehearsal(t)
	f, task := r.ledger, r.fixture.first
	run := func(settings ...string) ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), "python3", filepath.Join(r.fixture.repository, "loops/loop.py"))
		cmd.Dir, cmd.Env = f.workspace, append(slices.Clone(r.env), settings...)
		return cmd.CombinedOutput()
	}
	out, err := run("STUB_STOP_AFTER_READY=1")
	if err == nil || !strings.Contains(string(out), "fixture stopped after publishing epic task PR") {
		t.Fatalf("first invocation did not stop after publishing the draft: %v\n%s", err, out)
	}
	assertEpicTaskState(t, f.workspace, task, "in_review")
	lifecycleResult(t, f.run("--json", "epic", "withdraw", r.fixture.epic, "--actor", "human:mark", "--reason", "Stop before merge"), "epic.withdraw")
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	if shown["target"] == nil || shown["epic_merge"] != nil {
		t.Fatalf("expected a withdrawn run target without a merge attempt: %v", shown)
	}
	status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
	if status["epic_run"] != nil || status["ci_candidates"] == nil {
		t.Fatalf("expected a withdrawn hand-off still eligible for CI observation: %v", status)
	}

	installed := filepath.Join(r.state, "installed-fid")
	unaccepted := filepath.Join(r.state, "unaccepted-fid")
	writeDoneExecutable(t, unaccepted, []byte("#!/bin/sh\nexec "+shellLiteral(installed)+" \"$@\"\n"))
	record := filepath.Join(f.configHome, "fid/accepted-build.json")
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(r.state, "calls.jsonl")
	for _, executable := range []string{unaccepted, installed} {
		before := string(mustReadCommandFile(t, calls))
		events := startEventCount(t, f.workspace)
		out, err = run("LOOP_FID="+executable, "STUB_FAIL_QUALITY=1")
		if err != nil {
			t.Fatalf("restart of withdrawn run: %v\n%s", err, out)
		}
		after := strings.TrimPrefix(string(mustReadCommandFile(t, calls)), before)
		for _, line := range strings.Split(strings.TrimSpace(after), "\n") {
			var row struct {
				Kind string
				Args []string
			}
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				t.Fatal(err)
			}
			if row.Kind == "merge" || row.Kind == "ready" || row.Kind == "agent" ||
				(row.Kind == "fid" && len(row.Args) >= 3 && slices.Equal(row.Args[:3], []string{"--json", "rework", "ci-failure"})) {
				t.Errorf("restart attempted to advance withdrawn work: %s", line)
			}
		}
		if startEventCount(t, f.workspace) != events {
			t.Errorf("restart with %s changed the ledger", filepath.Base(executable))
		}
		assertEpicTaskState(t, f.workspace, task, "in_review")
		writeBackupTestFile(t, record, r.acceptance)
	}
}
