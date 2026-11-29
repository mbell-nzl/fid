package journal

import (
	"io/fs"
	"path/filepath"

	fiddb "github.com/mbell-nzl/fid/internal/db"
)

// ReadIdempotent checks a refreshed projection before an external observation.
// Writers must repeat the lookup under their write lock before appending: this
// read only avoids running helpers for an already recorded keyed request.
func ReadIdempotent(root string, migrations fs.FS, request IdempotencyRequest) (IdempotencyOutcome, bool, error) {
	if _, err := EnsureProjectionFresh(root, migrations); err != nil {
		return IdempotencyOutcome{}, false, err
	}
	conn, err := fiddb.Open(filepath.Join(workspaceLedgerDir(root), "fid.sqlite"))
	if err != nil {
		return IdempotencyOutcome{}, false, err
	}
	defer func() { _ = conn.Close() }()
	return ReplayIdempotent(conn, request)
}
