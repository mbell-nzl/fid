package epicmerge

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/policy"
)

func VerifyPaths(paths, protected, targetBlocked []string, frozen, current policy.Effective) error {
	// The first version cannot run both versions of changed checks.
	patterns := policy.JoinEpicPaths(protected, targetBlocked, frozen.EpicBlockedPaths(), current.EpicBlockedPaths())
	reason, err := policy.EpicPathProblem(paths, patterns)
	if err != nil {
		return err
	}
	if reason != "" {
		return fmt.Errorf("%s", reason)
	}
	return nil
}
