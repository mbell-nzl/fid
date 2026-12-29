package next

import (
	"fmt"
	"time"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
)

func prepareConflicts(options Options) (Options, error) {
	type key struct {
		handoff, head string
		target        epicrecord.TaskTarget
	}
	keyFor := func(handoff, head string, target *epicrecord.TaskTarget) key {
		k := key{handoff: handoff, head: head}
		if target != nil {
			k.target = *target
		}
		return k
	}
	type captured struct {
		preview mergePreview
		err     error
	}
	previews := map[key]captured{}
	read := options
	read.inspectConflict = func(root, handoff, head string, target *epicrecord.TaskTarget) (policy.Source, *defaultconflict.Evidence, error) {
		p, err := prepareConflict(root, handoff, head, target)
		previews[keyFor(handoff, head, target)] = captured{p, err}
		if err != nil {
			return policy.Source{}, nil, err
		}
		return p.source, p.evidence, nil
	}
	if _, err := journal.EnsureProjectionFresh(options.WorkspaceRoot, options.MigrationsFS); err != nil {
		return options, err
	}
	conn, err := openProjection(options.WorkspaceRoot)
	if err != nil {
		return options, err
	}
	defer func() { _ = conn.Close() }()
	work, err := issues.ReadWork(conn, options.WorkspaceRoot)
	if err != nil {
		return options, err
	}
	// Preflight only the merge evidence. The scheduling clock is still read
	// exactly once, by the refreshed planner after acquiring the write lock.
	if _, err := readReviews(conn, read, work, time.Now()); err != nil {
		return options, err
	}
	options.inspectConflict = func(root, handoff, head string, target *epicrecord.TaskTarget) (policy.Source, *defaultconflict.Evidence, error) {
		p, ok := previews[keyFor(handoff, head, target)]
		if !ok {
			return policy.Source{}, nil, fmt.Errorf("hand-off changed before merge inspection; retry next")
		}
		if p.err != nil {
			return policy.Source{}, nil, p.err
		}
		return p.preview.Recheck(root, target)
	}
	return options, nil
}
