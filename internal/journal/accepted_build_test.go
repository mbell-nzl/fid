package journal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
)

// Exercise the projection and lock entry points directly, even without
// project discovery in front of them.
func TestUnacceptedBuildRefusesJournalEntryPoints(t *testing.T) { //nolint:paralleltest // The journal guard reads the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	root, journalFile := journalEditsWorkspace(t, false)
	ledger := config.LedgerDir(root)
	journalCopy, _ := journalEditsWorkspace(t, false)
	projectionCopy, _ := journalEditsWorkspace(t, false)
	for _, row := range []struct{ root, member string }{
		{journalCopy, config.JournalDirName},
		{projectionCopy, config.DatabaseFileName},
	} {
		alias := filepath.Join(config.LedgerDir(row.root), row.member)
		if err := os.RemoveAll(alias); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(ledger, row.member), alias); err != nil {
			t.Fatal(err)
		}
	}
	hardlinkedJournal, copiedJournalFile := journalEditsWorkspace(t, false)
	hardlinkedProjection, _ := journalEditsWorkspace(t, false)
	for _, row := range []struct{ source, alias string }{
		{journalFile, copiedJournalFile},
		{filepath.Join(ledger, config.DatabaseFileName), filepath.Join(config.LedgerDir(hardlinkedProjection), config.DatabaseFileName)},
	} {
		if err := os.Remove(row.alias); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(row.source, row.alias); err != nil {
			t.Fatal(err)
		}
	}
	database := filepath.Join(ledger, config.DatabaseFileName)
	if err := os.WriteFile(database, []byte("invalid SQLite"), 0o600); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(configHome, "fid")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(map[string]any{
		"current": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "previous": "",
		"current_digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"ledgers":        []string{ledger}, "backup_folders": []string{"project-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "accepted-build.json"), record, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ name, root string }{
		{"protected root", root},
		{"linked journal", journalCopy},
		{"linked projection", projectionCopy},
		{"hard-linked journal", hardlinkedJournal},
		{"hard-linked projection", hardlinkedProjection},
	} {
		t.Run(row.name, func(t *testing.T) {
			assertJournalEntryPointsRefused(t, row.root, database)
		})
	}
}

func assertJournalEntryPointsRefused(t *testing.T, root, database string) {
	t.Helper()
	ledger := config.LedgerDir(root)
	migrations := testProjectMigrationsFS(t)
	for _, row := range []struct {
		name string
		run  func() error
	}{
		{"preview", func() error { _, err := AppliedHistoryChanges(root); return err }},
		{"fresh read", func() error { _, err := EnsureProjectionFresh(root, migrations); return err }},
		{"rebuild", func() error { _, err := RebuildLedger(ledger, migrations); return err }},
		{"lock", func() error {
			return WithLedgerLock(ledger, LockOwner{Command: "protected probe"}, func(*WriteLock) error {
				t.Error("unaccepted build acquired a protected ledger lock")
				return nil
			})
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			var refused *config.BuildAccessError
			if err := row.run(); !errors.As(err, &refused) || refused.Reason != "unaccepted-build" {
				t.Fatalf("expected build refusal before journal access, got %v", err)
			}
			if data, err := os.ReadFile(database); err != nil || string(data) != "invalid SQLite" {
				t.Fatalf("projection changed: %q, %v", data, err)
			}
			if _, err := os.Lstat(filepath.Join(ledger, lockDirectoryName)); !os.IsNotExist(err) {
				t.Fatalf("lock directory exists after refusal: %v", err)
			}
		})
	}
}
