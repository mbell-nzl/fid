package journal

import (
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
)

// OpenReadOnlyProjection reads a fresh installed projection without updating
// its cached file statistics. If the journal needs replay or revalidation,
// build a private in-memory projection with the ordinary replay rules. This
// lets a facts report read the canonical ledger without installing anything
// or taking a write lock. The caller owns the returned cleanup function.
func OpenReadOnlyProjection(root string, migrations fs.FS) (*sql.DB, func(), error) {
	ledger := workspaceLedgerDir(root)
	if err := config.CheckLedgerAccess(os.Getenv, ledger); err != nil {
		return nil, nil, err
	}
	state, err := inspectProjectionFreshness(ledger, currentValidationBuild(), nil, fiddb.OpenReadOnly)
	if err != nil {
		return nil, nil, err
	}
	if !state.replaced && state.decision == fiddb.ProjectionFresh && !state.validation {
		conn, err := fiddb.OpenReadOnly(filepath.Join(ledger, config.DatabaseFileName))
		if err != nil {
			return nil, nil, err
		}
		return conn, func() { _ = conn.Close() }, nil
	}
	conn, cleanup, err := newValidationProjection(migrations)
	if err != nil {
		return nil, nil, err
	}
	if _, err := replayRebuild(conn, filepath.Join(ledger, config.JournalDirName)); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("read-only projection replay: %w", err)
	}
	return conn, cleanup, nil
}
