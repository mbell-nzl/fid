package journal

import (
	"database/sql/driver"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"modernc.org/sqlite"
)

var replaceOnValidationRead sync.Map

func init() {
	sqlite.MustRegisterScalarFunction("fid_test_read_validation_revision", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if replace, ok := replaceOnValidationRead.LoadAndDelete(args[0]); ok {
			if err := replace.(func() error)(); err != nil {
				return nil, err
			}
		}
		return args[0], nil
	})
}

func TestProjectionValidatesReplacementBetweenReads(t *testing.T) {
	t.Parallel()
	root, journalPath := journalEditsWorkspace(t, false)
	ledger := config.LedgerDir(root)
	dbPath := filepath.Join(ledger, "fid.sqlite")
	migrations := testProjectMigrationsFS(t)
	// With trusted journal stats, the read needn't take the lock to refresh them.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(journalPath, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := RebuildWorkspace(root, migrations); err != nil {
		t.Fatal(err)
	}
	readerBuild := validationBuild{Revision: t.Name()}
	writerBuild := validationBuild{Revision: "writer-build"}
	installValidationReadHook(t, dbPath, readerBuild)
	replaceOnValidationRead.Store(readerBuild.Revision, func() error {
		return WithLock(root, LockOwner{Command: "replace projection"}, func(lock *WriteLock) error {
			if _, err := rebuildWorkspaceLocked(lock, migrations); err != nil {
				return err
			}
			conn, err := fiddb.Open(dbPath)
			if err != nil {
				return err
			}
			defer closeReplayDB(conn)
			return recordJournalValidation(conn, writerBuild)
		})
	})
	t.Cleanup(func() { replaceOnValidationRead.Delete(readerBuild.Revision) })
	result, err := ensureProjectionFreshForBuild(ledger, migrations, nil, readerBuild)
	if err != nil || result.Decision != fiddb.ProjectionFresh || result.ReplayStats.EventsReplayed != 0 {
		t.Fatalf("reader returned %+v, %v, want clean without replay", result, err)
	}
	if _, pending := replaceOnValidationRead.Load(readerBuild.Revision); pending {
		t.Fatal("reader did not reach the replacement hook")
	}

	installed := openReplayDB(t, dbPath)
	var revision string
	err = installed.QueryRow("SELECT vcs_revision FROM projection_validation WHERE key='default'").Scan(&revision)
	closeProjectDB(t, installed)
	if err != nil {
		t.Fatal(err)
	}
	if revision != readerBuild.Revision {
		t.Fatalf("installed projection was validated by %q, want %q", revision, readerBuild.Revision)
	}
	opens := countSQLiteOpens(t, ledger)
	result, err = ensureProjectionFreshForBuild(ledger, migrations, nil, readerBuild)
	if err != nil || result.Decision != fiddb.ProjectionFresh {
		t.Fatalf("unchanged projection returned %+v, %v, want clean", result, err)
	}
	opens.assertClosed(t, 1)
}

func installValidationReadHook(t *testing.T, path string, build validationBuild) {
	t.Helper()
	conn := openReplayDB(t, path)
	defer closeProjectDB(t, conn)
	if err := recordJournalValidation(conn, build); err != nil {
		t.Fatal(err)
	}
	// Run the replacement as the reader queries the old build stamp, after
	// its checkpoint read. The replacement has the ordinary table and no hook.
	if _, err := conn.Exec(`
		ALTER TABLE projection_validation RENAME TO previous_validation;
		CREATE VIEW projection_validation AS
			SELECT key, fid_test_read_validation_revision(vcs_revision) AS vcs_revision, vcs_modified
			FROM previous_validation;
	`); err != nil {
		t.Fatal(err)
	}
}
