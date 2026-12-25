package backup

import (
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestGitGroupCleanupWaitIsBoundedAndIgnoresZombies(t *testing.T) {
	t.Parallel()
	// Keep a child in a private process group and leave it unreaped after
	// killing it, so the group cannot disappear until the test ends.
	command := exec.Command("sleep", "30")
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	}()
	group := command.Process.Pid
	started := time.Now()
	if err := waitForGitGroup(group); err == nil || !strings.Contains(err.Error(), "git process group") {
		t.Fatalf("wait for a live group = %v, want a cleanup failure", err)
	}
	if elapsed := time.Since(started); elapsed < 2*time.Second || elapsed > 5*time.Second {
		t.Fatalf("wait for a live group took %s, want a bounded cleanup wait", elapsed)
	}
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := waitForGitGroup(group); err != nil {
		t.Fatalf("wait for a killed, unreaped group = %v, want success", err)
	}
	if err := syscall.Kill(-group, 0); err != nil {
		t.Fatalf("unreaped group no longer exists: %v", err)
	}
}
