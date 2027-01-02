package epicmerge

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicrun"
)

// Supplement the full repair comparison with the edits against Git's
// automatic merge and the resolved conflict paths against pinned main.
// These comparisons detect repair replays without earlier epic work.
// Include intermediate merge commits as well as checked and handed-off heads.
func (h BranchHistory) repairComparisons(root string, changes []recordedChange) ([]recordedChange, map[string]map[string]bool, error) {
	exempt := map[string]map[string]bool{}
	verified := map[string]bool{}
	var scoped []recordedChange
	for i, change := range changes {
		task := change.TaskID
		repair, ok := h.Repairs[task]
		if !ok || repair.LandingFix != nil {
			continue
		}
		changes[i].RepairMain = repair.Main.Commit
		if exempt[repair.Main.Commit] == nil {
			source, err := historyChanges(root, h.Start, repair.Main.Commit)
			if err != nil {
				return nil, nil, err
			}
			exempt[repair.Main.Commit] = map[string]bool{}
			for _, commit := range source {
				exempt[repair.Main.Commit][commit.Head] = true
			}
		}
		if !verified[task] {
			tree, err := InspectUpdateTree(root, repair.Base, repair.Main.Commit)
			if err != nil {
				return nil, nil, err
			}
			if tree.Tree != repair.Tree || !slices.Equal(tree.Conflicts, repair.Conflicts) {
				return nil, nil, fmt.Errorf("git merge tree has changed since repair %s was created", task)
			}
			verified[task] = true
		}
		comparisons, err := repairDeltas(root, change, repair)
		if err != nil {
			return nil, nil, err
		}
		scoped = append(scoped, comparisons...)
	}
	return append(changes, scoped...), exempt, nil
}

func repairDeltas(root string, change recordedChange, repair epicrun.Update) ([]recordedChange, error) {
	missing, err := UpdateNeeded(root, change.Head, repair.Main.Commit)
	if err != nil || missing {
		return nil, err
	}
	// Git's automatic tree retains unrelated cleanly merged changes,
	// including edits elsewhere in the same file.
	deltas := []recordedChange{{
		historyChange: historyChange{Base: repair.Tree, Head: change.Head},
		Subject:       change.Subject,
		TaskID:        change.TaskID,
		RepairMain:    repair.Main.Commit,
		BaseTree:      true,
	}}
	// Some conflicts (such as a binary file) leave one side's content in
	// the automatic tree. Choosing that side is still a resolution; compare
	// the conflict paths against main even when they have no automatic delta.
	if len(repair.Conflicts) > 0 {
		deltas = append(deltas, recordedChange{
			historyChange: historyChange{Base: repair.Main.Commit, Head: change.Head},
			Subject:       change.Subject,
			TaskID:        change.TaskID,
			PathScope:     strings.Join(repair.Conflicts, "\x00"),
			RepairMain:    repair.Main.Commit,
		})
	}
	return deltas, nil
}
