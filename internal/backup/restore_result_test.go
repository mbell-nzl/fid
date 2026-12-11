package backup

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/export"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestRestoreSuccessDoesNotReadInstalledGenesis(t *testing.T) {
	t.Parallel()
	options, want := restoreResultFixture(t)
	var published bool
	got, ledger, err := restore(options, func(options RestoreOptions, archive, commit, id, ledger string) (export.ImportResult, error) {
		imported, err := importArchive(options, archive, commit, id, ledger)
		if err == nil {
			published = true
			// Simulate the post-import genesis read failing, without altering
			// any imported bytes. Publication has already succeeded.
			if err := os.Rename(filepath.Join(ledger, config.JournalDirName), filepath.Join(t.TempDir(), "journal")); err != nil {
				t.Fatal(err)
			}
		}
		return imported, err
	})
	if !published {
		t.Fatalf("import never succeeded: %v", err)
	}
	if err != nil || got != want {
		t.Fatalf("restore after successful import = %+v, %v; want %+v", got, err, want)
	}
	if ledger != config.LedgerDir(options.WorkspaceRoot) {
		t.Fatalf("ledger = %s, want %s", ledger, config.LedgerDir(options.WorkspaceRoot))
	}
	if _, err := os.Stat(filepath.Join(ledger, config.ImportBindingFileName)); err != nil {
		t.Fatalf("installed ledger marker is missing: %v", err)
	}
	if left, err := filepath.Glob(filepath.Join(filepath.Dir(ledger), "fid-restore-*")); err != nil || len(left) != 0 {
		t.Fatalf("scratch directories left = %v, %v", left, err)
	}
}

func restoreResultFixture(t *testing.T) (RestoreOptions, Restored) {
	t.Helper()
	members := historicalMembers(t)
	var want Restored
	if err := json.Unmarshal(members["manifest.json"], &want); err != nil {
		t.Fatal(err)
	}
	var genesis journal.Event
	if err := genesis.UnmarshalJSON(bytes.SplitN(members["journal/00000001.jsonl"], []byte("\n"), 2)[0]); err != nil {
		t.Fatal(err)
	}
	hash, err := journal.HashEvent(genesis)
	if err != nil {
		t.Fatal(err)
	}
	want.GenesisEventHash = hash
	want.ArchiveDigest = "sha256:" + strings.Repeat("a", 64)
	// The result must come from journal contents, even with an incorrect
	// genesis hash in the backup wrapper (which restore does not validate).
	payload, err := json.Marshal(manifest{Schema: ManifestSchema, ProjectID: want.ProjectID, ArchiveDigest: want.ArchiveDigest, GenesisEventHash: "sha256:" + strings.Repeat("b", 64)})
	if err != nil {
		t.Fatal(err)
	}
	members[ManifestName] = payload
	repository, tree := memberFolder(t, want.ProjectID, members)
	commit, err := repository.output(strings.NewReader("Restore fixture\n"), "commit-tree", tree)
	if err != nil {
		t.Fatal(err)
	}
	want.Commit = commit
	if _, err := repository.text("update-ref", "refs/heads/main", commit); err != nil {
		t.Fatal(err)
	}
	root := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	if err := config.EnsureProjectIdentity(root, want.ProjectID); err != nil {
		t.Fatal(err)
	}
	configHome := t.TempDir()
	if err := config.SetBackupTarget(filepath.Join(configHome, "fid", "config.toml"), repository.workingDir); err != nil {
		t.Fatal(err)
	}
	return RestoreOptions{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS,
			Environment: append(os.Environ(), "HOME="+t.TempDir(), "XDG_CONFIG_HOME="+configHome)},
		want
}
