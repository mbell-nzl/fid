package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
)

func TestUnacceptedBuildRefusesLinkedProjectionSidecars(t *testing.T) { //nolint:paralleltest // Protect isolated projects via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	for _, row := range []struct {
		name, suffix string
		link         func(string, string) error
	}{
		{"rollback journal hard link", "-journal", os.Link},
		{"WAL hard link", "-wal", os.Link},
		{"shared memory hard link", "-shm", os.Link},
		{"rollback journal symlink", "-journal", os.Symlink},
		{"WAL symlink", "-wal", os.Symlink},
		{"shared memory symlink", "-shm", os.Symlink},
	} {
		t.Run(row.name, func(t *testing.T) {
			original, independent := clonePristineWorkspace(t), clonePristineWorkspace(t)
			ledger := config.LedgerDir(original)
			id, err := config.ReadProjectIdentity(original)
			if err != nil {
				t.Fatal(err)
			}
			protectedSidecar := filepath.Join(ledger, config.DatabaseFileName) + row.suffix
			if err := os.WriteFile(protectedSidecar, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			// SQLite resolves the projection symlink and opens its sidecars
			// beside the external database, outside the candidate ledger.
			projection := filepath.Join(config.LedgerDir(independent), config.DatabaseFileName)
			external := filepath.Join(t.TempDir(), config.DatabaseFileName)
			if err := os.Rename(projection, external); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(external, projection); err != nil {
				t.Fatal(err)
			}
			alias := external + row.suffix
			if err := row.link(protectedSidecar, alias); err != nil {
				t.Fatal(err)
			}
			protectTestLedgers(t, configHome, []string{ledger}, []string{id})
			before := grammarTree(t, ledger)
			result := grammarExecute(independent, "--json", "issue", "create", "--kind", "task", "--title", "Rehearsal only",
				"--actor", "human:mark", "--idempotency-key", "linked-sidecar")
			if result.err == nil || cli.ExitCode(result.err) != 4 || result.stdout != "" ||
				!strings.Contains(result.stderr, "unaccepted-build") || !strings.Contains(result.stderr, protectedRevision) {
				t.Errorf("expected protected sidecar refusal, got %#v", result)
			}
			if !reflect.DeepEqual(before, grammarTree(t, ledger)) {
				t.Errorf("rehearsal changed protected ledger files")
			}
			if t.Failed() {
				return
			}
			if err := os.Remove(alias); err != nil {
				t.Fatal(err)
			}
			result = grammarExecute(independent, "--json", "issue", "create", "--kind", "task", "--title", "Independent projection",
				"--actor", "human:mark", "--idempotency-key", "independent-sidecar")
			if result.err != nil || !strings.Contains(result.stdout, `"ok":true`) {
				t.Fatalf("independent projection was refused: %#v", result)
			}
			if !reflect.DeepEqual(before, grammarTree(t, ledger)) {
				t.Fatal("independent projection changed protected files")
			}
		})
	}
}
