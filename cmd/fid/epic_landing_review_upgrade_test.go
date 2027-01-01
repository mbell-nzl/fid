package main

import (
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestCaughtUpEpicLandingReviewProjectionUpgrade(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	runFIDCommand(t, root, "init", "--prefix", "FID")
	runFIDCommand(t, root, "issue", "create", "--kind", "task", "--title", "Existing work", "--actor", "human:mark")
	before := executeCommandForTest(root, "--json", "issue", "list")
	path := filepath.Join(config.LedgerDir(root), config.DatabaseFileName)
	conn, err := fiddb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	down, err := fs.ReadFile(fidmigrations.FS, "0062_epic_landing_reviews.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	stopDown, err := fs.ReadFile(fidmigrations.FS, "0064_epic_run_stops.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	updateDown, err := fs.ReadFile(fidmigrations.FS, "0063_epic_updates.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	landingDown, err := fs.ReadFile(fidmigrations.FS, "0065_epic_landing_evidence.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{string(landingDown), string(stopDown), string(updateDown), string(down), `UPDATE schema_migrations SET version=61`, `UPDATE projection_meta SET projection_schema_version=44`} {
		if _, err := conn.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	after := executeCommandForTest(root, "--json", "issue", "list")
	if before.err != nil || after.err != nil || after.stdout != before.stdout {
		t.Fatalf("upgrade changed existing tasks: %#v -> %#v", before, after)
	}
	conn, err = fiddb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	for _, table := range []string{"epic_landing_reviews", "epic_landing_review_answers"} {
		var count int
		if err := conn.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("upgraded projection table %s: count %d, %v", table, count, err)
		}
	}
	var migration int
	if err := conn.QueryRow(`SELECT version FROM schema_migrations`).Scan(&migration); err != nil || migration != fiddb.ActiveMigrationVersion {
		t.Fatalf("caught-up projection migration = %d, %v; want %d", migration, err, fiddb.ActiveMigrationVersion)
	}
}
