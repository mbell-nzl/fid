package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
)

func TestCheckHouseStyleLongValues(t *testing.T) {
	t.Parallel()
	name := "check-" + strings.Repeat("long", 20)
	path := strings.Repeat("long artifact path ", 5) + "\x1b[2J.out"
	f := leanJourneyFixture(t, fmt.Sprintf("\n[checks.%s]\nrun=['true']\ntimeout='1m'\nartifacts=[%q]\n", name, path))
	writeBackupTestFile(t, filepath.Join(f.workspace, path), "kept")
	runGitForTest(t, f.workspace, "add", ".")
	runGitForTest(t, f.workspace, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false", "commit", "-m", "Keep long artifact")
	args := []string{"check", name, "--hold", "HLD-aaaaaa", "--actor", "agent:claude-builder", "--idempotency-key", "long"}
	got := f.run(args...)
	want := "● Checking\n  " + name + "…\n✓\n  " + name + "\n  passed · counts for hand-off\n  Kept\n  " + cli.EscapeControlText(path) + "\n"
	if got.err != nil || got.stderr != "" || got.stdout != want {
		t.Fatalf("long check = %#v, want %q", got, want)
	}
	if again := f.run(args...); again != got {
		t.Fatalf("keyed retry = %#v, want %#v", again, got)
	}
}

func TestCheckHouseStyleEmpty(t *testing.T) {
	t.Parallel()
	f := plannedStartFixture(t, "in_progress", stringPointer("standard"))
	got := f.run("check", "--hold", "HLD-aaaaaa", "--actor", "agent:claude-builder", "--idempotency-key", "empty")
	if got.err != nil || got.stderr != "" || got.stdout != "✓ No checks required for Standard\n" {
		t.Fatalf("empty check = %#v", got)
	}
}
