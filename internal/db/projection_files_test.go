package db

import (
	"path/filepath"
	"testing"
)

func TestAppliedJournalFileMigration(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "projection.sqlite")
	if err := MigrateUp(path, baselineMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	if err := MigrateUp(path, testMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	conn, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB(t, conn)
	assertTableColumns(t, conn, "projection_files", []string{"file", "size", "mtime_ns", "applied_bytes", "digest", "recorded_at_ns"})
	assertPrimaryKeyColumns(t, conn, "projection_files", []string{"file"})
	assertTableColumns(t, conn, "projection_validation", []string{"key", "vcs_revision", "vcs_modified"})
	assertPrimaryKeyColumns(t, conn, "projection_validation", []string{"key"})
	record := ProjectionFile{"2026-12-05.jsonl", 12, 34, 10, "sha256:example", 56}
	if err := WriteProjectionFile(conn, record); err != nil {
		t.Fatal(err)
	}
	record.AppliedBytes, record.Digest = 12, "sha256:advanced"
	if err := WriteProjectionFile(conn, record); err != nil {
		t.Fatal(err)
	}
	got, err := ReadProjectionFiles(conn)
	if err != nil || len(got) != 1 || got[0] != record {
		t.Fatalf("file round trip = %v/%v", got, err)
	}
	if err := MigrateDown(path, testMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	assertTableDoesNotExist(t, conn, "projection_files")
	assertTableDoesNotExist(t, conn, "projection_validation")
}
