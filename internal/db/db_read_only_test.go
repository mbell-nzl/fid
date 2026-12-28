package db

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenReadOnlyProtectsProjection(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "projection.sqlite")
	if conn, err := OpenReadOnly(path); err == nil {
		_ = conn.Close()
		t.Fatal("read-only open created a missing database")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("missing database was created: %v", err)
	}
	conn, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec("CREATE TABLE facts (value TEXT); INSERT INTO facts VALUES ('recorded')"); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	closeDB(t, conn)
	read, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB(t, read)
	if _, err := read.Exec("UPDATE facts SET value='changed'"); err == nil {
		t.Fatal("read-only connection accepted an update")
	}
	var value string
	if err := read.QueryRow("SELECT value FROM facts").Scan(&value); err != nil || value != "recorded" {
		t.Fatalf("read fact = %q, %v", value, err)
	}
}
