package mergework

import (
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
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
