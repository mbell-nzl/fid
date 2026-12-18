package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"golang.org/x/sys/unix"
)

func TestRestoreTargetLockRefusalIsTypedAndRetryable(t *testing.T) {
	t.Parallel()
	fixture := newBackupFixture(t)
	original, id := fixture.project()
	fixture.setTarget(fixture.target)
	decodeBackupSuccess(t, fixture.backup(original, "--json"))
	workspace := fixture.restoreWorkspace(id)
	before := snapshotWorkspace(t, filepath.Dir(config.LedgerDir(workspace)))
	tip := fixture.targetMain()

	// Import locks the repository directory inode while installing a ledger.
	// Keep that exact lock held across both contenders, as another restore does.
	owner, err := os.Open(workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close() }()
	if err := unix.Flock(int(owner.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	text := fixture.restore(workspace)
	if cli.ExitCode(text.err) != 4 || text.stdout != "" || !strings.Contains(text.stderr, "\n  reason: lock-unavailable") {
		t.Errorf("text restore = %#v, want a retryable lock-unavailable refusal", text)
	}
	failure := decodeRestoreFailure(t, fixture.restore(workspace, "--json"), 4)
	if failure.Code != "lock-unavailable" || failure.Category != "conflict" || !failure.Retryable || failure.Subject != nil ||
		mustJSON(t, failure.Details) != mustJSON(t, map[string]any{"lock_path": gittest.ResolvedPath(t, workspace)}) {
		t.Errorf("failure = %+v, want lock-unavailable naming %s", failure, workspace)
	}
	if !reflect.DeepEqual(before, snapshotWorkspace(t, filepath.Dir(config.LedgerDir(workspace)))) || fixture.targetMain() != tip {
		t.Fatal("refused restore changed the repository or backup target")
	}
	if err := unix.Flock(int(owner.Fd()), unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	restored, _ := decodeRestoreSuccess(t, fixture.restore(workspace, "--json"))
	if restored.ProjectID != id || restored.Commit != tip {
		t.Fatalf("retry = %+v, want %s at %s", restored, id, tip)
	}
}
