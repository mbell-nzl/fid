package backup

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
)

func TestGitNetworkGuard(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	if err := os.MkdirAll(config.LedgerDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	err := journal.WithLock(root, journal.LockOwner{Command: "guard probe"}, func(*journal.WriteLock) error {
		// Even a guard mutation cannot contact a remote: git rejects the unknown
		// option before doing any network work.
		return streamGit(root, os.Environ(), nil, io.Discard, "fetch", "--fid-guard-probe-invalid-option")
	})
	if err == nil || !strings.Contains(err.Error(), "under journal write lock") {
		t.Fatalf("git network guard: %v", err)
	}
}
