package db

import (
	"path/filepath"
	"testing"
)

func TestProjectionAdmissionMigration(t *testing.T) {
	t.Parallel()
	migrator, conn := newTestMigrator(t, filepath.Join(t.TempDir(), "projection.sqlite"), testMigrationsFS(t))
	defer closeMigrator(t, migrator, conn)
	if err := migrator.Migrate(47); err != nil {
		t.Fatal(err)
	}
	assertTableDoesNotExist(t, conn, "projection_event_ids")
	if err := migrator.Up(); err != nil {
		t.Fatal(err)
	}
	assertTableColumns(t, conn, "projection_event_ids", []string{"event_id", "event_hash", "line_hash", "line", "file", "occurred_date"})
	assertPrimaryKeyColumns(t, conn, "projection_event_ids", []string{"event_id"})
	assertTableColumns(t, conn, "projection_aggregates", []string{"type", "id", "sequence"})
	assertPrimaryKeyColumns(t, conn, "projection_aggregates", []string{"type", "id"})
	assertTableColumns(t, conn, "projection_dates", []string{"date", "sequence"})
	assertPrimaryKeyColumns(t, conn, "projection_dates", []string{"date"})
	if err := migrator.Migrate(47); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"projection_event_ids", "projection_aggregates", "projection_dates"} {
		assertTableDoesNotExist(t, conn, table)
	}
}
