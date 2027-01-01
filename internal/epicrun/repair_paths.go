package epicrun

import (
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/policy"
)

// EditedPaths measures a repair against Git's recorded automatic merge tree.
// Resolving a conflict counts even when the chosen side has no tree delta.
func (r Repair) EditedPaths(root, head string) ([]string, error) {
	paths, err := policy.ChangedPaths(root, r.Tree, head)
	if err != nil {
		return nil, err
	}
	return RepairEvidencePaths(paths, r.Conflicts), nil
}

// RepairEvidencePaths retains the ordinary base-to-head paths and adds the
// repair's edits, including deletions that cancel incoming main changes.
func RepairEvidencePaths(committed, edited []string) []string {
	paths := append(slices.Clone(committed), edited...)
	slices.Sort(paths)
	return slices.Compact(paths)
}

// CompareTask returns the paths used to select checks and review profiles,
// together with the exact repair-specific subset to retain in the hand-off.
func CompareTask(root, task string, target *epicrecord.TaskTarget, repair *Repair) (policy.Comparison, []string, error) {
	comparison, err := policy.Compare(root, task, target)
	if err != nil || repair == nil {
		return comparison, nil, err
	}
	edited, err := repair.EditedPaths(root, comparison.Head)
	if err != nil {
		return policy.Comparison{}, nil, &checkrecord.Refusal{Code: "comparison-unavailable", TaskID: task, Message: "cannot compare the repair to its automatic merge tree", Details: map[string]any{"ref": comparison.Ref, "problem": err.Error()}}
	}
	comparison.Paths = RepairEvidencePaths(comparison.Paths, edited)
	return comparison, edited, nil
}

// ValidateRepairEvidence binds the recorded edits to the path set that chose
// checks and review profiles. Replay has the recorded trees and path evidence,
// but need not have the original Git objects in the new workspace.
func ValidateRepairEvidence(repair *Repair, edited, paths []string, headTree string) error {
	if repair == nil {
		if len(edited) != 0 {
			return fmt.Errorf("ordinary task has repair path evidence")
		}
		return nil
	}
	// A confirmed CI failure can disappear when the repair is built again.
	// An empty edit set is valid only for the exact clean automatic tree.
	if len(edited) == 0 && (len(repair.Conflicts) != 0 || headTree != repair.Tree) {
		return fmt.Errorf("repair hand-off requires its edited paths")
	}
	if !slices.IsSorted(edited) || len(slices.Compact(slices.Clone(edited))) != len(edited) {
		return fmt.Errorf("repair hand-off requires its edited paths")
	}
	for _, conflict := range repair.Conflicts {
		if !slices.Contains(edited, conflict) {
			return fmt.Errorf("repair hand-off omits conflicting path %q", conflict)
		}
	}
	for _, path := range edited {
		if !slices.Contains(paths, path) {
			return fmt.Errorf("repair path %q is missing from hand-off policy paths", path)
		}
	}
	return nil
}
