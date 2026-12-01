package db

import (
	"database/sql"
	"testing"
)

func schemaObjectSQL(t *testing.T, conn interface{ QueryRow(string, ...any) *sql.Row }, objectType, name string) (string, bool) {
	t.Helper()
	var statement string
	err := conn.QueryRow(`SELECT sql FROM sqlite_schema WHERE type = ? AND name = ?`, objectType, name).Scan(&statement)
	if err == sql.ErrNoRows {
		return "", false
	}
	if err != nil {
		t.Fatalf("query schema object %s:%s: %v", objectType, name, err)
	}
	return statement, true
}

func assertIntegrityCheckClean(t *testing.T, conn interface{ QueryRow(string, ...any) *sql.Row }) {
	t.Helper()
	var result string
	if err := conn.QueryRow(`PRAGMA integrity_check`).Scan(&result); err != nil {
		t.Fatalf("PRAGMA integrity_check: %v", err)
	}
	if result != "ok" {
		t.Fatalf("PRAGMA integrity_check = %q, want ok", result)
	}
}
