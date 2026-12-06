//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckSlotsTaskWaitsForEpicValidation(t *testing.T) {
	t.Parallel()
	j := newSlotJourney(t, "")
	made := j.call(j.roots[0], "issue", "create", "--kind", "epic", "--title", "Slot validation", "--scheduling", "prioritised", "--actor", "human:test", "--idempotency-key", "epic")
	epic := p21PathString(t, made, "result", "issue", "id")
	j.call(j.roots[0], "epic", "validation", "add", epic, "--claim", "Slot validation", "--verifier", "check:sleep", "--actor", "human:test", "--idempotency-key", "validation")
	p := &slotProcess{cmd: j.command(j.roots[1], "epic", "validation", "verify", epic, "--actor", "human:test", "--idempotency-key", "verify")}
	p.cmd.Env = append(p.cmd.Env, "TMPDIR="+t.TempDir())
	p.cmd.Stdout, p.cmd.Stderr = &p.out, &p.stderr
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p22Write(t, j.state, "checkout.release", ""); _ = p.cmd.Process.Kill(); _ = p.cmd.Wait() })
	waitFile(t, filepath.Join(j.state, "checkout.start"))
	task := j.start(0, "task-waits")
	waiting := j.waiting()
	holders := waiting["holders"].([]any)
	if waiting["task_id"] != j.tasks[0] || len(holders) != 1 || holders[0].(map[string]any)["task_id"] != epic {
		t.Fatalf("task did not wait for epic's shared slot: %v", waiting)
	}
	if _, err := os.Stat(filepath.Join(j.state, filepath.Base(j.roots[0])+".start")); !os.IsNotExist(err) {
		t.Fatalf("waiting task started before epic released its slot: %v", err)
	}
	p22Write(t, j.state, "checkout.release", "")
	j.wait(p)
	check := p21Path(t, p23Envelope(t, p.out.String()), "result", "checks").([]any)[0].(map[string]any)
	if check["outcome"] != "passed" {
		t.Fatalf("epic check failed: %v", check)
	}
	checkout := holders[0].(map[string]any)["worktree"].(string)
	if _, err := os.Stat(filepath.Dir(checkout)); !os.IsNotExist(err) {
		t.Errorf("verification checkout leaked: %s: %v", checkout, err)
	}
	j.stamp(0, "start")
	j.release(0)
	j.wait(task)
}
