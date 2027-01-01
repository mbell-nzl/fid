package epicrun

import (
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/policy"
)

// UpdateConflict attests the automatic merge tree and conflict paths for the
// observed default and epic tips, plus restrictions read at those tips.
type UpdateConflict struct {
	Tree         string   `json:"tree"`
	PathBytes    [][]byte `json:"path_bytes"`
	BlockedPaths []string `json:"blocked_paths"`
}

func (c UpdateConflict) Problem(run Permission) (string, error) {
	paths := policy.PathsFromBytes(c.PathBytes)
	if !validCommit(c.Tree) || len(paths) == 0 || !slices.IsSorted(paths) ||
		!slices.Equal(c.BlockedPaths, policy.JoinEpicPaths(c.BlockedPaths)) {
		return "", fmt.Errorf("invalid restricted update conflict evidence")
	}
	reason, err := policy.EpicPathProblem(paths, policy.JoinEpicPaths(run.ProtectedPaths, c.BlockedPaths))
	if err != nil || reason != "" {
		return reason, err
	}
	if doc := RestrictedPlanDocument(run, paths); doc != "" {
		return fmt.Sprintf("epic update conflicts with approved plan document %q", doc), nil
	}
	return "", nil
}
