//go:build linux

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
)

func TestEpicValidationPassTerminalBoundary(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Review complete", "--verifier", "review:code", "--actor", "agent:builder", "--idempotency-key", "claim"), "epic.validation.add")
	args := []string{"--json", "epic", "validation", "pass", epic, "V1", "--actor", "human:mark", "--reason", "Reviewed the evidence", "--idempotency-key", "pass"}
	assertRefusals := func() {
		t.Helper()
		before := snapshotWorkspacePersistence(t, f.workspace)
		for _, streams := range []struct{ input, stderr bool }{{false, true}, {true, false}, {false, false}} {
			got := runEpicPassWithStreams(t, f, args, streams.input, streams.stderr)
			if cli.ExitCode(got.err) != 2 || got.stdout != "" || !strings.Contains(got.stderr, "standard input and standard error must be terminals") {
				t.Fatalf("input terminal=%t stderr terminal=%t: %#v", streams.input, streams.stderr, got)
			}
			assertJSONFailureCode(t, got.stderr, "epic.validation.pass", "invalid-argument")
			if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
				t.Fatal("refused pass changed the projection or journal")
			}
		}
		got := runEpicPassWithStreams(t, f, args[1:], false, false)
		if cli.ExitCode(got.err) != 2 || got.stdout != "" || !strings.Contains(strings.Join(strings.Fields(got.stderr), " "), "standard input and standard error must be terminals") || !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
			t.Fatalf("human-output refusal = %#v", got)
		}
	}
	assertRefusals()
	first := runEpicPassWithStreams(t, f, args, true, true)
	lifecycleResult(t, first, "epic.validation.pass")
	assertRefusals() // Even a retry of a recorded decision needs both terminals.
	before := snapshotWorkspacePersistence(t, f.workspace)
	if got := runEpicPassWithStreams(t, f, args, true, true); got != first || !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
		t.Fatalf("terminal retry = %#v, want %#v with no new record", got, first)
	}
}

func TestEpicValidationPassReason(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Review complete", "--verifier", "review:code", "--actor", "agent:builder", "--idempotency-key", "claim"), "epic.validation.add")
	args := []string{"--json", "epic", "validation", "pass", epic, "V1", "--actor", "human:mark", "--reason"}
	before := snapshotWorkspacePersistence(t, f.workspace)
	for _, tc := range []struct{ reason, message string }{
		{"", "a reason is required"},
		{" \t\n ", "a reason is required"},
		{"<tasks you checked and what you decided>", "<tasks you checked and what you decided>"},
		{"Ran the fixture in <seconds> seconds", "<seconds>"},
		{"Measured <秒>", "<秒>"},
	} {
		got := runEpicPassWithStreams(t, f, append(args, tc.reason), true, true)
		if cli.ExitCode(got.err) != 2 || got.stdout != "" {
			t.Fatalf("reason %q: %#v, want refusal", tc.reason, got)
		}
		assertJSONFailureCode(t, got.stderr, "epic.validation.pass", "invalid-argument")
		var failure struct {
			Error struct{ Message string }
		}
		if err := json.Unmarshal([]byte(got.stderr), &failure); err != nil || !strings.Contains(failure.Error.Message, tc.message) {
			t.Fatalf("reason %q: %s, want message naming %q", tc.reason, got.stderr, tc.message)
		}
		if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
			t.Fatal("refused reason changed the projection or journal")
		}
	}
	got := runEpicPassWithStreams(t, f, append(args[1:], "Ran the fixture in <seconds> seconds"), true, true)
	if cli.ExitCode(got.err) != 2 || got.stdout != "" || !strings.Contains(got.stderr, "<seconds>") || !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
		t.Fatalf("human-output placeholder refusal = %#v", got)
	}
	for _, reason := range []string{"Measured 5 < 10 seconds", "Measured <5 s", "Measured <5 s>"} {
		result, _ := lifecycleResult(t, runEpicPassWithStreams(t, f, append(args, reason), true, true), "epic.validation.pass")
		decision := f.run("sql", "SELECT reason FROM person_decisions WHERE id='"+result["decision_id"].(string)+"'")
		var rows []struct{ Reason string }
		if decision.err != nil || json.Unmarshal([]byte(decision.stdout), &rows) != nil || len(rows) != 1 || rows[0].Reason != reason {
			t.Fatalf("recorded decision for %q = %#v", reason, decision)
		}
	}
}

func runEpicPassWithStreams(t *testing.T, f *statusFixture, args []string, inputTTY, errorTTY bool) commandExecutionResult {
	t.Helper()
	screen := &display.Screen{Width: 120, Height: 60}
	out, readOut := humanTestDestination(t, nil)
	var errorScreen *display.Screen
	if errorTTY {
		errorScreen = screen
	}
	errout, readErr := humanTestDestination(t, errorScreen)
	cmd := newRootCommandAt(f.workspace)
	cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, f.commandEnvironment()))
	cmd.SetIn(strings.NewReader(""))
	if inputTTY {
		_, follower := openTerminal(t, *screen)
		cmd.SetIn(follower)
	}
	cmd.SetOut(out)
	cmd.SetErr(errout)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return commandExecutionResult{stdout: readOut(), stderr: readErr(), err: err}
}
