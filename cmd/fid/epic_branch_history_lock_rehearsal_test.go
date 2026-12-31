//go:build fid_epic_rehearsal

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/mergework"
)

//nolint:paralleltest // Observes Git subprocesses using a shim on process-wide PATH.
func TestPreApprovalRehearsalEpicHistoryReplayOutsideWriteLock(t *testing.T) {
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	identityGit(t, m.f.workspace, "checkout", "--detach", m.request.Base)
	independent := reportCommit(t, m.f, "independent.md")
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", independent)
	m.greenDefault(t, independent)

	log := observeReplayLocks(t, m.f.workspace)
	assertScan := func(operation string) {
		t.Helper()
		content, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), "held\n") {
			t.Errorf("%s held the ledger write lock during replay: %s", operation, content)
		}
		count := strings.Count(string(content), "\n")
		// One distinct recorded change and one independent commit require
		// just one replay comparison, even across identical captures.
		if count != 1 {
			t.Errorf("%s compared the task change %d times, want once", operation, count)
		}
		writeBackupTestFile(t, log, "")
	}
	ctx := context.Background()
	if err := mergework.VerifyEpicRunBranches(ctx, m.options, m.epic, m.request.Target.RunID, m.runner(t)); err != nil {
		t.Fatalf("independent main advance refused: %v", err)
	}
	assertScan("run gate")
	permit := m.permit(t)
	assertScan("permit gate")
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, permit, m.runner(t))
	if err != nil || attempt.ID == "" {
		t.Fatalf("eligible attempt refused: %+v, %v", attempt, err)
	}
	assertScan("attempt gate")
}

func observeReplayLocks(t *testing.T, root string) string {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "replays")
	writeBackupTestFile(t, log, "")
	writeDoneExecutable(t, filepath.Join(dir, "git"), []byte(`#!/bin/sh
case " $* " in
  *" merge-tree --write-tree --name-only --no-messages "*)
    if [ -d "$FID_TEST_REPLAY_LOCK" ]; then
      printf 'held\n' >> "$FID_TEST_REPLAY_LOG"
    else
      printf 'free\n' >> "$FID_TEST_REPLAY_LOG"
    fi
    ;;
esac
exec "$FID_TEST_REAL_GIT" "$@"
`))
	t.Setenv("FID_TEST_REAL_GIT", realGit)
	t.Setenv("FID_TEST_REPLAY_LOCK", filepath.Join(config.LedgerDir(root), "write.lock"))
	t.Setenv("FID_TEST_REPLAY_LOG", log)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}
