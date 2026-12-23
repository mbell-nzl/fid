package journal

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const projectionLockProbeLedger = "FID_TEST_PROJECTION_LOCK_PROBE_LEDGER"

func TestProjectionFreshnessPreservesSQLiteReadLock(t *testing.T) {
	t.Parallel()
	root, journalPath := journalEditsWorkspace(t, false)
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(journalPath, old, old); err != nil {
		t.Fatal(err)
	}
	migrations := testProjectMigrationsFS(t)
	if _, err := RebuildWorkspace(root, migrations); err != nil {
		t.Fatal(err)
	}
	ledger := config.LedgerDir(root)
	conn, err := fiddb.Open(filepath.Join(ledger, "fid.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer closeProjectDB(t, conn)
	tx, err := conn.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var rowCount int
	if err := tx.QueryRow("SELECT count(*) FROM projection_validation").Scan(&rowCount); err != nil {
		t.Fatal(err)
	}

	configHome := t.TempDir()
	probe := func(phase, want string) {
		t.Helper()
		child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestProjectionSQLiteWriterProcess$")
		child.Dir = root
		child.Env = append(os.Environ(), projectionLockProbeLedger+"="+ledger, "XDG_CONFIG_HOME="+configHome)
		out, err := child.CombinedOutput()
		line, _, _ := strings.Cut(string(out), "\n")
		if err != nil || line != want {
			t.Fatalf("%s: writer output = %q, %v; want %q", phase, out, err, want)
		}
	}
	probe("before freshness", "writer blocked")
	if result, err := EnsureProjectionFresh(root, migrations); err != nil || result.Decision != fiddb.ProjectionFresh {
		t.Fatalf("freshness = %+v, %v; want clean", result, err)
	}
	probe("after freshness", "writer blocked")
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	probe("after read transaction rolls back", "writer committed")
}

func TestProjectionSQLiteWriterProcess(t *testing.T) {
	t.Parallel()
	ledger := os.Getenv(projectionLockProbeLedger)
	if ledger == "" {
		return
	}
	err := WithLedgerLock(ledger, LockOwner{Command: "test SQLite writer"}, func(_ *WriteLock) error {
		conn, err := fiddb.Open(filepath.Join(ledger, "fid.sqlite"))
		if err != nil {
			return err
		}
		defer closeReplayDB(conn)
		if _, err := conn.Exec("PRAGMA busy_timeout=0"); err != nil {
			return err
		}
		_, err = conn.Exec("UPDATE projection_validation SET vcs_revision='writer-probe'")
		var busy *sqlite.Error
		switch {
		case err == nil:
			fmt.Println("writer committed")
		case errors.As(err, &busy) && busy.Code() == sqlite3.SQLITE_BUSY:
			fmt.Println("writer blocked")
		default:
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
