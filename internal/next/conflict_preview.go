package next

import (
	"fmt"
	"time"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
)

func prepareConflicts(options Options, acquirePRTransition func() error) (Options, error) {
	type key struct{ handoff, base, head string }
	type captured struct {
		preview mergePreview
		err     error
	}
	previews := map[key]captured{}
	read := options
	read.inspectMerge = func(root, handoff, base, head string) (defaultconflict.Inspection, error) {
		p, err := prepareConflict(root, handoff, head)
		previews[key{handoff, base, head}] = captured{p, err}
		if err != nil {
			return defaultconflict.Inspection{}, err
		}
		return p.inspection, nil
	}
	// Bind remote observations to the immutable hand-off and the same default
	// tip as the local preview. Only the pre-lock pass can contact GitHub.
	type prKey struct{ handoff, url, head, ref, commit string }
	type confirmation struct {
		target updateTarget
		err    error
	}
	confirmations := map[prKey]confirmation{}
	prIdentity := func(h handoffrecord.Record, e defaultconflict.Evidence) prKey {
		return prKey{h.ID, h.PR, h.Head, e.DefaultRef, e.DefaultCommit}
	}
	read.confirmPR = func(h handoffrecord.Record, e defaultconflict.Evidence) error {
		k := prIdentity(h, e)
		if c, ok := confirmations[k]; ok {
			return c.err
		}
		if err := acquirePRTransition(); err != nil {
			confirmations[k] = confirmation{err: err}
			return err
		}
		target, err := confirmDraftPR(options.WorkspaceRoot, h, e, options.GitHubRunner)
		confirmations[k] = confirmation{target, err}
		return err
	}
	options.confirmPR = func(h handoffrecord.Record, e defaultconflict.Evidence) error {
		c, ok := confirmations[prIdentity(h, e)]
		if !ok {
			return fmt.Errorf("PR open state was not confirmed before claiming; retry next")
		}
		if c.err != nil {
			return c.err
		}
		target, err := readUpdateTarget(options.WorkspaceRoot)
		if err != nil || target != c.target {
			return fmt.Errorf("local PR source changed during confirmation; retry next")
		}
		return nil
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
	// Preflight the merge preview and any required PR confirmation. The scheduling clock is still read
	// exactly once, by the refreshed planner after acquiring the write lock.
	if _, err := readReviews(conn, read, work, time.Now()); err != nil {
		return options, err
	}
	options.inspectMerge = func(root, handoff, base, head string) (defaultconflict.Inspection, error) {
		p, ok := previews[key{handoff, base, head}]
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
