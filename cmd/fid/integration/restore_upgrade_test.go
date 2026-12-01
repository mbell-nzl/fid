//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
)

func TestBackupWipeRestoreAcrossSimulatedUpgrade(t *testing.T) {
	t.Parallel()
	journey := newBackupJourney(t)
	backupJourneyFID(t, journey.env, journey.workspace, "issue", "create", "--kind", "task", "--title", "Survives an upgrade", "--actor", "human:fixture", "--idempotency-key", "upgrade-task").expectExit(t, 0)
	before := backupJourneyFID(t, journey.env, journey.workspace, "--json", "issue", "list")
	before.expectExit(t, 0)
	backupJourneyFID(t, journey.env, journey.workspace, "backup").expectExit(t, 0)
	id, err := config.ReadProjectIdentity(journey.workspace)
	if err != nil {
		t.Fatal(err)
	}
	// These Event families existed at schema 44. Lower only the recorded
	// projection version to simulate a backup made before migration 45.
	// The original archive digest deliberately remains unchanged.
	olderBackupProjection(t, journey, id, fiddb.ActiveMigrationVersion-1)
	if err := os.RemoveAll(config.LedgerDir(journey.workspace)); err != nil {
		t.Fatal(err)
	}
	backupJourneyFID(t, journey.env, journey.workspace, "restore").expectExit(t, 0)
	after := backupJourneyFID(t, journey.env, journey.workspace, "--json", "issue", "list")
	after.expectExit(t, 0)
	if before.stdout.String() != after.stdout.String() {
		t.Fatalf("restored tasks differ: before=%s after=%s", before.stdout.String(), after.stdout.String())
	}
	backupJourneyFID(t, journey.env, journey.workspace, "rebuild").expectExit(t, 0)
	rebuilt := backupJourneyFID(t, journey.env, journey.workspace, "--json", "issue", "list")
	rebuilt.expectExit(t, 0)
	if rebuilt.stdout.String() != after.stdout.String() {
		t.Fatal("rebuild changed the restored tasks")
	}
	conn, err := fiddb.Open(config.WorkspacePathsForRoot(journey.workspace).DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var version int
	if err := conn.QueryRow(`SELECT version FROM schema_migrations`).Scan(&version); err != nil || version != fiddb.ActiveMigrationVersion {
		t.Fatalf("restored projection = %d, %v; want current schema", version, err)
	}
}

func olderBackupProjection(t *testing.T, journey backupJourney, id string, version int) {
	t.Helper()
	clone := filepath.Join(journey.base, "edit-backup")
	git := func(args ...string) {
		t.Helper()
		command := exec.Command("git", args...)
		command.Env = journey.env
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	git("clone", "-q", "--branch=main", "--template=", journey.target, clone)
	for _, name := range []string{"manifest.json", "backup.json"} {
		path := filepath.Join(clone, id, name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		m["projection_schema"] = version
		data, err = json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("-C", clone, "add", ".")
	git("-C", clone, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false", "commit", "-qm", "Simulate an older fid backup")
	git("-C", clone, "push", "-q", "origin", "HEAD:main")
}
