//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestConcurrentVerifyRunsKeyOnce(t *testing.T) {
	t.Parallel()
	root, binary := handoffJourneyRepo(t, true)
	state := t.TempDir()
	calls, release := filepath.Join(state, "calls"), filepath.Join(state, "release")
	argv, _ := json.Marshal([]string{"sh", "-c", `echo run >> "$1"; while [ ! -f "$2" ]; do sleep 0.02; done`, "check", calls, release})
	f, err := os.OpenFile(filepath.Join(root, ".fid.toml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprintf(f, "\n[checks.once]\nrun=%s\ntimeout='20s'\n", argv)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	closureRun(t, root, "git", "add", ".fid.toml")
	closureRun(t, root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Concurrent verify check")
	closureRun(t, root, "git", "update-ref", "refs/remotes/origin/trunk", "HEAD")
	e := p21Run(t, binary, root, "--json", "issue", "create", "--kind", "epic", "--title", "Verify once", "--scheduling", "prioritised", "--actor", "human:mark", "--idempotency-key", "epic")
	epic := p21PathString(t, e, "result", "issue", "id")
	p21Run(t, binary, root, "--json", "epic", "validation", "add", epic, "--claim", "Runs once", "--verifier", "check:once", "--actor", "agent:builder", "--idempotency-key", "claim")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	commands := make([]*exec.Cmd, 2)
	outputs := make([]bytes.Buffer, 2)
	for i := range commands {
		commands[i] = exec.CommandContext(ctx, binary, "--json", "epic", "validation", "verify", epic, "--actor", "agent:builder", "--idempotency-key", "same")
		commands[i].Dir = root
		commands[i].Stdout = &outputs[i]
		commands[i].Stderr = &outputs[i]
		if err := commands[i].Start(); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(calls); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("check did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Give the overlapping request time to reach the check/key boundary.
	time.Sleep(300 * time.Millisecond)
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for i, cmd := range commands {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("verify %d: %v %s", i, err, outputs[i].String())
		}
	}
	if raw := readP21File(t, calls); string(raw) != "run\n" {
		t.Errorf("checks ran more than once: %s", raw)
	}
	if outputs[0].String() != outputs[1].String() {
		t.Fatalf("different result/Event:\n%s\n%s", outputs[0].String(), outputs[1].String())
	}
	p24AssertRebuildMapParity(t, root, binary)
}
