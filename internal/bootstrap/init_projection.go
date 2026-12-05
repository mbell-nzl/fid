package bootstrap

import (
	"time"

	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/projectioncmp"
)

func readStagedProjection(path string, started time.Time) (projectioncmp.Snapshot, error) {
	conn, err := fiddb.Open(path)
	if err != nil {
		return nil, err
	}
	defer closeBootstrapDB(conn)
	if err := projectioncmp.ValidateLocal(conn, started, projectioncmp.CurrentBuild(), true); err != nil {
		return nil, err
	}
	return projectioncmp.Read(conn)
}

func compareStagedProjections(before, after projectioncmp.Snapshot) error {
	return projectioncmp.Compare(before, after)
}
