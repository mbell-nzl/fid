//go:build fid_epic_rehearsal

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestPreApprovalRehearsalLoopInterruptParksBuilder(t *testing.T) {
	t.Parallel()
	r := newEpicLoopRehearsal(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", filepath.Join(r.fixture.repository, "loops/loop.py"))
	cmd.Dir = r.ledger.workspace
	cmd.Env = append(r.env, "STUB_INTERRUPT_BUILDER=1", "TMPDIR="+r.state)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	logPath := filepath.Join(r.state, "interrupt.log")
	log, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	waited := false
	defer func() {
		if t.Failed() {
			// The loop and its builder may have their own process groups.
			var pids []int
			if raw, err := os.ReadFile(filepath.Join(r.state, "builder-pids")); err == nil {
				_ = json.Unmarshal(raw, &pids)
			}
			for _, pid := range append(pids, cmd.Process.Pid) {
				if pid > 1 {
					_ = syscall.Kill(-pid, syscall.SIGKILL)
				}
			}
		}
		if !waited {
			<-exited
		}
	}()
	waitMarker := func(name string) {
		for {
			if _, err := os.Stat(filepath.Join(r.state, name)); err == nil {
				return
			}
			select {
			case err := <-exited:
				waited = true
				t.Fatalf("loop exited before %s: %v\n%s", name, err, mustReadCommandFile(t, logPath))
			case <-ctx.Done():
				t.Fatalf("waiting for %s: %v\n%s", name, ctx.Err(), mustReadCommandFile(t, logPath))
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	waitMarker("builder-ready")
	// Terminal Ctrl-C goes to the foreground process group, not just the
	// original launcher PID. The builder itself has its own process group.
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	waitMarker("park-started")
	checkouts, err := filepath.Glob(filepath.Join(r.state, "fid-agent-instructions-*"))
	if err != nil || len(checkouts) != 1 {
		t.Fatalf("trusted loop checkout did not survive until park: %v, %v", checkouts, err)
	}
	// A second Ctrl-C during cleanup must not interrupt the child's park.
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	// Keep the park blocked beyond subprocess.run's interrupt grace period.
	// The launcher must await cleanup before removing the trusted checkout.
	select {
	case err := <-exited:
		waited = true
		t.Fatalf("launcher exited while its child's park was blocked: %v\n%s", err, mustReadCommandFile(t, logPath))
	case <-time.After(time.Second):
	}
	writeBackupTestFile(t, filepath.Join(r.state, "park-release"), "release")
	err = <-exited
	waited = true
	output := string(mustReadCommandFile(t, logPath))
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 || !strings.Contains(output, "Ctrl-C") {
		t.Fatalf("interrupted loop exit: %v\n%s", err, output)
	}
	shown, _ := lifecycleResult(t, r.ledger.run("--json", "show", r.fixture.first), "issue.show")
	kept, ok := shown["kept"].(map[string]any)
	if shown["working"] != nil || !ok || kept["mode"] != "interrupted" || kept["reason"] != "Ctrl-C" || kept["here"] != true {
		t.Fatalf("active build was not parked in its original worktree: %v\n%s", shown, output)
	}
	status, _ := lifecycleResult(t, r.ledger.run("--json", "status"), "project.status")
	latest, ok := status["backup"].(map[string]any)["latest"].(map[string]any)
	if !ok || latest["outcome"] != "pushed" {
		t.Fatalf("interrupted build was not backed up before exit: %v\n%s", status["backup"], output)
	}
	if checkouts, err := filepath.Glob(filepath.Join(r.state, "fid-agent-instructions-*")); err != nil || len(checkouts) != 0 {
		t.Fatalf("private checkouts left after child exit: %v, %v", checkouts, err)
	}
	if executables, err := filepath.Glob(filepath.Join(r.state, "fid-accepted-executable-*")); err != nil || len(executables) != 0 {
		t.Fatalf("private executables left after child exit: %v, %v", executables, err)
	}
}
