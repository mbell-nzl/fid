package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/projectioncmp"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestStatusFixtureClonesPreserveStateAndIsolation(t *testing.T) {
	t.Parallel()
	const started = 123 * time.Hour // A separate base from the command goldens.
	first := cloneStatusFixtureAt(t, started, "", "builder")
	second := cloneStatusFixtureAt(t, started, "", "work tree")
	for _, setting := range []struct{ repository, key, want string }{
		{first.workspace, "maintenance.auto", "false"},
		{first.workspace, "gc.auto", "0"},
		{privateFixtureOrigin(first.workspace), "receive.autogc", "false"},
	} {
		if got := strings.TrimSpace(identityGit(t, setting.repository, "config", "--local", "--get", setting.key)); got != setting.want {
			t.Fatalf("git config %s in %s = %q, want %q", setting.key, setting.repository, got, setting.want)
		}
	}
	want := snapshotStatusWorkspace(t, first.workspace)
	if got := snapshotStatusWorkspace(t, second.workspace); !reflect.DeepEqual(got, want) {
		t.Fatal("status clones differ before mutation")
	}
	for _, f := range []*statusFixture{first, second} {
		if width := display.VisibleWidth(filepath.Dir(f.workspace)); width != goldenTempPathWidth {
			t.Fatalf("golden parent width = %d, want %d", width, goldenTempPathWidth)
		}
	}
	base := reusableWorkspaceFixtureFor("status:" + started.String()).root
	baseBefore := snapshotStatusWorkspace(t, base)
	if !reflect.DeepEqual(baseBefore, want) {
		t.Fatal("status clone differs from cached base")
	}

	lifecycleResult(t, first.run("--json", "issue", "create", "--kind", "task", "--title", "Private clone task", "--lane", "standard", "--actor", "human:mark", "--idempotency-key", "isolation"), "issue.create")
	appendPolicy(t, first.workspace, "\n# Private clone policy\n")
	policyCommit(t, first.workspace)
	identityGit(t, first.workspace, "push", "-q", "origin", "trunk")
	first.setTarget()
	first.writeRecord(statusRecordLine{"pushed", time.Hour, ""})
	if got := snapshotStatusWorkspace(t, first.workspace); reflect.DeepEqual(got, want) {
		t.Fatal("mutated clone still equals base")
	}
	for _, root := range []string{base, second.workspace} {
		if got := snapshotStatusWorkspace(t, root); !reflect.DeepEqual(got, want) {
			t.Fatalf("write changed base or sibling %s", root)
		}
	}
	if _, err := os.Stat(second.configHome); !os.IsNotExist(err) {
		t.Fatalf("sibling user config exists: %v", err)
	}

	// The cache and its origin must outlive the first caller's cleanup.
	if err := os.RemoveAll(filepath.Dir(first.workspace)); err != nil {
		t.Fatal(err)
	}
	third := cloneStatusFixtureAt(t, started, "", "later")
	if got := snapshotStatusWorkspace(t, third.workspace); !reflect.DeepEqual(got, want) {
		t.Fatal("later clone differs from immutable base")
	}
	appendPolicy(t, third.workspace, "\n# Later private policy\n")
	policyCommit(t, third.workspace)
	identityGit(t, third.workspace, "push", "-q", "origin", "trunk")
	lifecycleResult(t, third.run("--json", "issue", "create", "--kind", "task", "--title", "Later clone task", "--actor", "human:mark", "--idempotency-key", "later"), "issue.create")
	for _, root := range []string{base, second.workspace} {
		if got := snapshotStatusWorkspace(t, root); !reflect.DeepEqual(got, want) {
			t.Fatalf("later write changed base or sibling %s", root)
		}
	}

	// A real cloned ledger write must retain full projection replay parity.
	before := snapshotCommandProjection(t, config.WorkspacePathsForRoot(third.workspace).DatabasePath)
	if _, err := journal.RebuildWorkspace(third.workspace, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
	after := snapshotCommandProjection(t, config.WorkspacePathsForRoot(third.workspace).DatabasePath)
	if err := projectioncmp.Compare(before, after); err != nil {
		t.Fatalf("cloned status replay differs: %v", err)
	}
}

// Only the private origin's location differs. Keep every other byte and mode,
// including the projection, journal, git refs, index and bare origin contents.
func snapshotStatusWorkspace(t *testing.T, root string) map[string]workspaceSnapshotEntry {
	t.Helper()
	snapshot := snapshotWorkspace(t, root)
	entry := snapshot[".git/config"]
	origin := strings.TrimSpace(identityGit(t, root, "remote", "get-url", "origin"))
	entry.Data = []byte(strings.ReplaceAll(string(entry.Data), origin, "<ORIGIN>"))
	snapshot[".git/config"] = entry
	return snapshot
}

func TestJournalStatusFixtureClonesPreserveStateAndIsolation(t *testing.T) {
	t.Parallel()
	first := cloneJournalStatusFixture(t)
	second := cloneJournalStatusFixture(t)
	want := snapshotWorkspace(t, pristineWorkspaceRoot)
	for _, f := range []*statusFixture{first, second} {
		if got := snapshotWorkspace(t, f.workspace); !reflect.DeepEqual(got, want) {
			t.Fatal("journal status clone differs from pristine base")
		}
	}
	lifecycleResult(t, first.run("--json", "issue", "create", "--kind", "task", "--title", "Journal clone isolation", "--actor", "human:mark", "--idempotency-key", "isolation"), "issue.create")
	if got := snapshotWorkspace(t, first.workspace); reflect.DeepEqual(got, want) {
		t.Fatal("journal write did not change clone")
	}
	for _, root := range []string{pristineWorkspaceRoot, second.workspace} {
		if got := snapshotWorkspace(t, root); !reflect.DeepEqual(got, want) {
			t.Fatalf("journal write changed base or sibling %s", root)
		}
	}
}
