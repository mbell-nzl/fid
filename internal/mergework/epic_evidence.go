package mergework

import (
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
)

func verifyEpicPaths(root string, h handoffrecord.Record, protected []string, target policy.Source, frozen, current policy.Effective) ([]string, error) {
	paths, err := policy.ChangedPaths(root, h.Base, h.Head)
	if err != nil {
		return nil, err
	}
	if !slices.Equal(paths, h.Paths()) {
		return nil, fmt.Errorf("committed paths differ from the hand-off")
	}
	basePaths, err := policy.EpicBlockedPathsAt(root, target)
	if err != nil {
		return nil, fmt.Errorf("epic branch path protection: %w", err)
	}
	return basePaths, epicmerge.VerifyPaths(paths, protected, basePaths, frozen, current)
}

func verifyRepairUpdate(root string, run epicrun.Permission, repair epicrun.Repair, h handoffrecord.Record, target, main policy.Source, frozen, current policy.Effective) ([]string, []string, error) {
	if h.Base != repair.Base {
		return nil, nil, fmt.Errorf("repair hand-off differs from the pinned epic update base")
	}
	for _, head := range []string{h.Head, main.Commit} {
		missing, err := epicmerge.UpdateNeeded(root, head, repair.Main.Commit)
		if err != nil {
			return nil, nil, err
		}
		if missing {
			return nil, nil, fmt.Errorf("repair must include the pinned main commit %s", repair.Main.Commit)
		}
	}
	// Only the edits beyond Git's own combination count as repair work.
	// Conflicting paths always count, even when a resolution takes one
	// side verbatim. The ordinary hand-off still binds all committed paths.
	paths, err := policy.ChangedPaths(root, repair.Tree, h.Head)
	if err != nil {
		return nil, nil, err
	}
	paths = append(paths, repair.Conflicts...)
	slices.Sort(paths)
	paths = slices.Compact(paths)
	if err := epicmerge.VerifyRepairPaths(run, repair, paths); err != nil {
		return nil, nil, err
	}
	blocked, err := policy.EpicBlockedPathsAt(root, target)
	if err != nil {
		return nil, nil, err
	}
	return blocked, paths, epicmerge.VerifyPaths(paths, run.ProtectedPaths, blocked, frozen, current)
}

// The automatic merge tree may have been collected or the repair resumed in
// another clone. Recreate it from its recorded immutable tips outside the
// journal lock, and refuse a different result.
func recreateRepairTree(o Options) error {
	var repair *epicrun.Repair
	err := withWrite(o, func(w writeContext) (journal.Event, error) {
		var err error
		repair, err = epicrun.ReadRepair(w.conn, o.TaskID)
		return journal.Event{}, err
	})
	if err != nil || repair == nil {
		return err
	}
	tree, err := epicmerge.InspectUpdateTree(o.WorkspaceRoot, repair.Base, repair.Main.Commit)
	if err != nil {
		return err
	}
	if tree.Tree != repair.Tree || !slices.Equal(tree.Conflicts, repair.Conflicts) {
		return fmt.Errorf("Git's merge tree has changed since repair %s was created", repair.RepairID)
	}
	return nil
}
