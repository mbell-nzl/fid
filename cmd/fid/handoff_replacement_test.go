package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/project"
)

func TestHandoffRejectsChangedReplacementRefs(t *testing.T) {
	t.Parallel()
	f := requiredCheckFixture(t, "['always']")
	writeBackupTestFile(t, filepath.Join(f.workspace, "notes.md"), "original task contents\n")
	runGitForTest(t, f.workspace, "add", "notes.md")
	runGitForTest(t, f.workspace, "commit", "-qm", "Task contents")
	base := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	writeBackupTestFile(t, filepath.Join(f.workspace, "notes.md"), "replacement task contents\n")
	runGitForTest(t, f.workspace, "add", "notes.md")
	// Preserve HEAD's parent and path set, so only the effective tree changes.
	runGitForTest(t, f.workspace, "commit", "--amend", "-qm", "Replacement task contents")
	replacement := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
	runGitForTest(t, f.workspace, "reset", "--hard", base)
	requiredNames(t, checkRequired(t, f, "checked-original-tree"))
	// The writer reads its clock after capturing the preview and taking the lock.
	changed := false
	f.clock = func() time.Time {
		if !changed {
			changed = true
			runGitForTest(t, f.workspace, "replace", base, replacement)
		}
		return statusNow
	}
	before := startEventCount(t, f.workspace)
	result := f.run(append([]string{"--json"}, handoffArgs("changed-replacement")...)...)
	if !changed {
		t.Fatal("hand-off did not reach the capture-to-lock boundary")
	}
	// A stale observation is retryable and retains the precise refusal reason.
	if cli.ExitCode(result.err) != 4 || !strings.Contains(result.stderr, "evidence changed; retry") || !strings.Contains(result.stderr, `"retryable":true`) || !strings.Contains(result.stderr, `"reason":"changed-during-capture"`) {
		t.Fatalf("hand-off accepted changed replacement evidence: %#v", result)
	}
	assertJSONFailureCode(t, result.stderr, "task.handoff", "repository-unavailable")
	if after := startEventCount(t, f.workspace); after != before {
		t.Fatalf("stale hand-off appended events: before=%d, after=%d", before, after)
	}
	fresh, err := project.ObserveHead(f.workspace)
	if err != nil || !fresh.Dirty {
		t.Fatalf("replacement did not invalidate clean-tree evidence: %#v/%v", fresh, err)
	}
	// The refusal retains the hold and task state; repairing Git permits the same key.
	runGitForTest(t, f.workspace, "replace", "-d", base)
	fields, _ := lifecycleResult(t, f.run(append([]string{"--json"}, handoffArgs("changed-replacement")...)...), "task.handoff")
	if fields["status"] != "in_review" {
		t.Fatalf("repaired hand-off: %v", fields)
	}
}
