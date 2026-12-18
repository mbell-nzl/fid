//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/journal"
)

func TestHouseRefusalUsesStderr(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name           string
		stdout, stderr *display.Screen
		noColor        string
		colour         bool
	}{
		{"pipes", nil, nil, "", false},
		{"stdout terminal", &display.Screen{Width: 140, Height: 40}, nil, "", false},
		{"stderr terminal", nil, &display.Screen{Width: 100, Height: 40}, "", true},
		{"NO_COLOR", nil, &display.Screen{Width: 100, Height: 40}, "1", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stdout, readOut := humanTestDestination(t, test.stdout)
			stderr, readErr := humanTestDestination(t, test.stderr)
			cmd := newRootCommandAt(t.TempDir())
			cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
				environ: []string{"NO_COLOR=" + test.noColor}, screen: display.TerminalScreen,
			}))
			cmd.SetOut(stdout)
			cmd.SetErr(stderr)
			cmd.SetArgs([]string{"show", "--bogus"})
			err := cmd.Execute()
			if cli.ExitCode(err) != 2 || readOut() != "" {
				t.Fatalf("refusal changed exit or stdout: %v", err)
			}
			want := "✗ error: unknown flag: --bogus\n  reason: invalid-argument; argument=--bogus, allowed=\n"
			if test.colour {
				want = "\033[31m✗ error: unknown flag: --bogus\033[0m\n\033[31m  reason: invalid-argument; argument=--bogus, allowed=\033[0m\n"
			}
			if got := readErr(); got != want {
				t.Fatalf("stderr = %q, want %q", got, want)
			}
		})
	}
}

func TestHouseRefusalWrapsAndKeepsBudgets(t *testing.T) {
	t.Parallel()
	cmd := newRootCommandAt(t.TempDir())
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	failure := cli.Failure{Code: cli.CodeIssueNotFound, Category: cli.CategoryNotFound, Message: "The requested issue could not be found in the current ledger; check its identifier", Details: map[string]any{"id": "FID-absent"}}
	cause := errors.New("missing")
	err := writeHumanFailure(cmd, "issue.show", failure, cause)
	want := "✗ error: The requested issue could not be found in the current ledger;\n" +
		"         check its identifier\n  reason: issue-not-found; id=FID-absent\n  → fid issue list\n"
	if err.Error() != cause.Error() || cli.ExitCode(err) != 3 || stdout.Len() != 0 || stderr.String() != want {
		t.Fatalf("failure = %v, stdout = %q, stderr = %q; want %q", err, stdout.String(), stderr.String(), want)
	}
	stderr.Reset()
	failure.Message = cli.BoundedMessage(strings.Repeat("é", 510) + "\x1bX")
	failure.Details["id"] = strings.Repeat("a", 172) + "\x1bX"
	_ = writeHumanFailure(cmd, "issue.get", failure, cause)
	want = "✗ error: " + strings.Repeat("é", 510) + "…\n  reason: issue-not-found;\n          id=" + strings.Repeat("a", 172) + "…\n"
	if stderr.String() != want || strings.Contains(stderr.String(), "\x1b") {
		t.Fatalf("budgets or escaping changed: %q; want %q", stderr.String(), want)
	}
}

func TestHouseJournalWarningUsesStderr(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		screen  *display.Screen
		noColor string
		colour  bool
	}{
		{"pipe", nil, "", false},
		{"terminal", &display.Screen{Width: 53, Height: 40}, "", true},
		{"NO_COLOR", &display.Screen{Width: 53, Height: 40}, "1", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			workspace := clonePristineWorkspace(t)
			created := executeCommandForTest(workspace, "label", "add", "edited-label", "--description", "Journal fixture", "--actor", "agent:test", "--idempotency-key", "warning")
			if created.err != nil {
				t.Fatalf("create label: %v %s", created.err, created.stderr)
			}
			changed := editExportJournal(t, workspace, false)
			cmd := newRootCommandAt(workspace)
			cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
				environ: []string{"NO_COLOR=" + test.noColor}, screen: display.TerminalScreen,
			}))
			var stdout bytes.Buffer
			stderr, readErr := humanTestDestination(t, test.screen)
			cmd.SetOut(&stdout)
			cmd.SetErr(stderr)
			for range 2 {
				if _, err := withJournalWarnings(cmd, workspace); err != nil {
					t.Fatal(err)
				}
			}
			lines := []string{"⚠ applied journal file", "  " + changed, "  changed; rebuilding projection"}
			if test.colour {
				for index, line := range lines {
					lines[index] = "\033[33m" + line + "\033[0m"
				}
			}
			want := strings.Join(lines, "\n") + "\n"
			if got := readErr(); stdout.Len() != 0 || got != want {
				t.Fatalf("stdout = %q, stderr = %q; want %q once", stdout.String(), got, want)
			}
		})
	}
}

func TestHouseDiagnosticMissingArguments(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		args []string
		name string
	}{
		{[]string{"sql"}, "query"},
		{[]string{"journal", "inspect"}, "event-id"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result := executeCommandForTest(t.TempDir(), test.args...)
			if result.err == nil || cli.ExitCode(result.err) != 7 || result.stdout != "" ||
				!strings.HasPrefix(result.stderr, "✗ error: ") || !strings.Contains(result.stderr, "<"+test.name+">") ||
				!strings.Contains(result.stderr, "\n  reason: ") {
				t.Fatalf("missing %s refusal = %#v", test.name, result)
			}
		})
	}
}

func TestHouseRefusalKeepsSpacedPaths(t *testing.T) {
	t.Parallel()
	cmd := newRootCommandAt(t.TempDir())
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	path := "/a directory with spaces/" + strings.Repeat("x", 70)
	failure := cli.Failure{Code: cli.CodeProjectNotFound, Message: "missing", Details: map[string]any{"path": path}}
	_ = writeHumanFailure(cmd, "issue.get", failure, errors.New("missing"))
	want := "✗ error: missing\n  reason: project-not-found;\n          path=" + path + "\n"
	if stderr.String() != want {
		t.Fatalf("structured path split: %q; want %q", stderr.String(), want)
	}
}

func TestHouseRefusalUsesStderrWidth(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		screen *display.Screen
		want   string
	}{
		{"floor", &display.Screen{Width: 20, Height: 40}, "✗ error: The requested issue could not be found in\n         the current ledger; check its identifier\n"},
		{"wide", &display.Screen{Width: 150, Height: 40}, "✗ error: The requested issue could not be found in the current ledger; check its identifier\n"},
		{"pipe", nil, "✗ error: The requested issue could not be found in the current ledger;\n         check its identifier\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			cmd := newRootCommandAt(t.TempDir())
			cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
				environ: []string{"NO_COLOR=1"}, screen: display.TerminalScreen,
			}))
			stdout, readOut := humanTestDestination(t, &display.Screen{Width: 240, Height: 40})
			stderr, readErr := humanTestDestination(t, test.screen)
			cmd.SetOut(stdout)
			cmd.SetErr(stderr)
			failure := cli.Failure{Code: cli.CodeInternalError, Message: "The requested issue could not be found in the current ledger; check its identifier"}
			if err := renderHumanFailure(cmd, "issue.get", failure); err != nil {
				t.Fatal(err)
			}
			if got := readErr(); got != test.want+"  reason: internal-error\n" || readOut() != "" {
				t.Fatalf("stderr = %q; want %q", got, test.want+"  reason: internal-error\n")
			}
		})
	}
}

func TestHouseJournalWarningNoChanges(t *testing.T) {
	t.Parallel()
	workspace := clonePristineWorkspace(t)
	cmd := newRootCommandAt(workspace)
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	if root, err := withJournalWarnings(cmd, workspace); err != nil || root != workspace || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("unchanged history = %q, %v, stdout = %q, stderr = %q", root, err, stdout.String(), stderr.String())
	}
}

func TestHouseDiagnosticReplayEvidence(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		cause error
		want  string
	}{
		{"parse", &journal.CorruptJournalError{File: "/journal path/events.jsonl", Line: 2, Err: errors.New("bad\nfield\x1b")},
			"✗ error: malformed journal entry at /journal path/events.jsonl:2\n  reason: journal-replay-stopped\n  parse error: bad\\nfield\\u001b\n  → read stopped - manual repair required\n"},
		{"precondition", &journal.PreconditionConflictError{File: "/journal/events.jsonl", Line: 2, EventID: "EVT-one", EventType: "issue.transitioned", Table: "issues", PK: map[string]any{"id": "FID-one"}, Expected: map[string]any{"status": "todo"}, Actual: map[string]any{"status": "done"}},
			"✗ error: replay precondition conflict at /journal/events.jsonl:2\n  reason: journal-replay-stopped\n  event: EVT-one (issue.transitioned)\n  entity: issues pk={id:FID-one}\n  expected: {status:todo}\n  actual: {status:done}\n  → read stopped - manual repair required\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			cmd := newRootCommandAt(t.TempDir())
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			if err := renderDiagnosticError(cmd, test.cause); err != nil {
				t.Fatal(err)
			}
			if cli.ExitCode(test.cause) != 7 || stdout.Len() != 0 || stderr.String() != test.want {
				t.Fatalf("diagnostic evidence = %q; want %q", stderr.String(), test.want)
			}
		})
	}
}

func TestHouseLockRecoveryGuidanceStaysLiteral(t *testing.T) {
	t.Parallel()
	cmd := newRootCommandAt(t.TempDir())
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	guidance := "Inspect the journal before running: rm -- \"$(printf '%b' '" + strings.Repeat(`\0001`, 30) + "')\". Then run fid maintenance check"
	cause := &journal.LockUnavailableError{LockPath: "/ledger/write.lock", RecoveryGuidance: guidance}
	failure := cli.Failure{Code: cli.CodeLockUnavailable, Message: "project write lock is unavailable: " + guidance, Details: map[string]any{"lock_path": cause.LockPath}}
	_ = writeHumanFailure(cmd, "project.rebuild", failure, cause)
	want := "✗ error: project write lock is unavailable:\n         " + guidance + "\n  reason: lock-unavailable; lock_path=/ledger/write.lock\n"
	if stderr.String() != want {
		t.Fatalf("recovery shell syntax was broken by layout: %q; want %q", stderr.String(), want)
	}
}
