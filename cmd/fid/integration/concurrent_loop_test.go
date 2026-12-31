//go:build integration && linux

package integration

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestConcurrentLoopPersonAndOrchestrator(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"approve", "waive"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			concurrentLoopDecisionJourney(t, action)
		})
	}
}

func concurrentLoopDecisionJourney(t *testing.T, action string) {
	t.Helper()
	j := newFirstLoop(t, "concurrent")
	other := gittest.AddWorktree(t, j.root)
	w := loopWorker{t, j.binary, other, "agent:person-builder"}
	task := w.create("task", "Person's change", "", "--priority", "1")
	taken := w.wantNext("", true, "new", task)
	hold := p21PathString(t, taken, "result", "hold", "id")
	w.call("start", "--hold", hold, "--actor", w.actor, "--idempotency-key", "person-start")
	p22Write(t, other, "person_test.go", "package example\n")
	closureRun(t, other, "git", "add", ".")
	closureRun(t, other, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Person's change")
	w.call("check", "--hold", hold, "--actor", w.actor, "--idempotency-key", "person-check")
	w.call("handoff", "--hold", hold, "--actor", w.actor, "--pr", "https://github.com/mbell-nzl/fid/pull/63", "--idempotency-key", "person-handoff")
	reviewer := loopWorker{t, j.binary, other, "agent:other-reviewer"}
	loopRound(reviewer, task, "APPROVE", "person-review", []string{"code", "test-adequacy"})
	// Concurrent new work stays behind an unapproved epic so the loop's scope
	// remains its original build/review item throughout this journey.
	epic := w.create("epic", "Future work", "")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", "-E", "-s", filepath.Join(integrationRepositoryRoot(), "loops/loop.py"))
	cmd.Dir, cmd.Env = j.root, j.env
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	waitFile(t, filepath.Join(j.state, "built"))
	beforeConfirm := func() error {
		// The person keeps their prompt open while the builder continues and the
		// orchestrator performs independent reads and writes against the same ledger.
		if err := os.WriteFile(filepath.Join(j.state, "release-build"), nil, 0o600); err != nil {
			return err
		}
		for _, args := range [][]string{{"status"}, {"show", j.task}, {"next"}, {"review", "list", j.task}} {
			if _, err := concurrentProjectionFID(ctx, j.binary, other, args...); err != nil {
				return err
			}
		}
		created, err := concurrentProjectionFID(ctx, j.binary, other, "issue", "create", "--kind", "task", "--epic", epic, "--title", "Orchestrator discovery", "--actor", "agent:orchestrator", "--idempotency-key", "orchestrator-create")
		if err != nil {
			return err
		}
		id := created["result"].(map[string]any)["issue"].(map[string]any)["id"].(string)
		_, err = concurrentProjectionFID(ctx, j.binary, other, "accept", id, "--actor", "human:mark", "--reason", "Planned for later")
		return err
	}
	args := []string{"--json", action, task, "--actor", "human:mark", "--reason", "Reviewed concurrently", "--idempotency-key", "person-decision"}
	if action == "waive" {
		args = append(args, "--lane", "routine")
	}
	out, stderr, err := approvalCorpusCommandWithPrompt(t, other, j.binary, beforeConfirm, args...)
	if err != nil {
		t.Fatalf("approve: %v %s %s", err, out, stderr)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("loop: %v\n%s", err, output.String())
	}
	if strings.Contains(output.String(), "lock-unavailable") {
		t.Fatal(output.String())
	}
	built, reviewed := false, false
	for _, call := range j.calls(t) {
		if call["kind"] == "build" {
			built = true
		}
		if call["kind"] == "review" {
			reviewed = true
		}
	}
	if !built || !reviewed {
		t.Fatalf("loop did not build and review: %s", output.String())
	}
	rounds := p21Run(t, j.binary, j.root, "--json", "review", "list", j.task)
	if len(rounds["result"].(map[string]any)["rounds"].([]any)) == 0 {
		t.Fatal("loop's task was not reviewed")
	}
	p24AssertRebuildMapParity(t, j.root, j.binary)
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
