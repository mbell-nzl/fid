package next

import (
	"fmt"
	"time"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
)

func prepareConflicts(options Options) (Options, error) {
	type key struct{ handoff, head string }
	type captured struct {
		preview mergePreview
		err     error
	}
	previews := map[key]captured{}
	read := options
	read.inspectMerge = func(root, handoff, head string) (defaultconflict.Inspection, error) {
		p, err := prepareConflict(root, handoff, head)
		previews[key{handoff, head}] = captured{p, err}
		if err != nil {
			return defaultconflict.Inspection{}, err
		}
		return p.inspection, nil
	}
	if _, err := journal.EnsureProjectionFresh(options.WorkspaceRoot, options.MigrationsFS); err != nil {
		return options, err
	}
	conn, err := openProjection(options.WorkspaceRoot)
	if err != nil {
		return options, err
	}
	defer func() { _ = conn.Close() }()
	work, err := issues.ReadWork(conn)
	if err != nil {
		return options, err
	}
	// Preflight only the merge evidence. The scheduling clock is still read
	// exactly once, by the refreshed planner after acquiring the write lock.
	if _, err := readReviews(conn, read, work, time.Now()); err != nil {
		return options, err
	}
	options.inspectMerge = func(root, handoff, head string) (defaultconflict.Inspection, error) {
		p, ok := previews[key{handoff, head}]
		if !ok {
			return defaultconflict.Inspection{}, fmt.Errorf("hand-off changed before merge inspection; retry next")
		}
		if p.err != nil {
			return defaultconflict.Inspection{}, p.err
		}
		return p.preview.Recheck(root)
	}
	return options, nil
}
