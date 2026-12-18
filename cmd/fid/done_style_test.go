package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/github"
)

func TestDoneHouseStyleEmpty(t *testing.T) {
	t.Parallel()
	f, _, _ := doneBuildFixture(t, "routine", false)
	before := startEventCount(t, f.workspace)
	got := runDone(t, f, func(context.Context, []string, []string) github.Result {
		t.Error("empty reconciliation contacted GitHub")
		return github.Result{}
	}, "done", "--actor", "agent:finisher")
	if got.err != nil || got.stderr != "" || got.stdout != "○ No tasks in review to reconcile\n" || startEventCount(t, f.workspace) != before {
		t.Fatalf("empty reconciliation = %#v", got)
	}
}

func TestDoneHouseStyleLongEpicReason(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	approveTestEpic(t, f, epic)
	reason := strings.Repeat("Every validation passed with the recorded evidence ", 5) + "\x1b[2J\nend"
	args := []string{"done", epic, "--actor", "human:mark", "--reason", reason, "--idempotency-key", "close"}
	got := f.run(args...)
	want := "✓ Closed " + epic + " · " + cli.EscapeControlText(reason)
	if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(got.stdout), " ") != want || strings.Count(got.stdout, "\n") < 2 {
		t.Fatalf("epic close = %#v, want wrapped %q", got, want)
	}
	for i, line := range strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n") {
		if len([]rune(line)) > 72 || i > 0 && !strings.HasPrefix(line, "  ") {
			t.Fatalf("epic line width/indentation: %q", line)
		}
	}
	if again := f.run(args...); again != got {
		t.Fatalf("epic retry = %#v, want %#v", again, got)
	}
}

func TestDoneHouseStyleReconciliation(t *testing.T) {
	t.Parallel()
	f, ids, facts := reconcileSubjects(t)
	stub := newReconcileStub(t, f.workspace)
	for _, remote := range facts {
		stub.add(remote)
	}
	stub.requests[reconcilePRKey(facts[4])] = map[string]any{"error": "offline for this PR"}
	got := stub.run("done", "--actor", "agent:finisher")
	if got.err != nil || got.stderr != "" {
		t.Fatalf("reconciliation = %#v", got)
	}
	for i, mark := range []string{"✓ Completed", "⚠ Waiting", "✗ Refused", "⚠ Waiting", "⚠ GitHub unavailable", "✗ Refused"} {
		if !strings.Contains(got.stdout, mark+" "+ids[i]+" · ") {
			t.Fatalf("missing %s %s: %s", mark, ids[i], got.stdout)
		}
	}
	if strings.Count(got.stdout, "  → ") != 5 || !strings.Contains(got.stdout, "(primary-review)") || !strings.Contains(got.stdout, "(ci)") {
		t.Fatalf("missing gates or separate repair lines: %s", got.stdout)
	}
}
