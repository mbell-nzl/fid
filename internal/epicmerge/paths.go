package epicmerge

import (
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/pathglob"
	"github.com/mbell-nzl/fid/internal/policy"
)

func VerifyPaths(paths, protected, targetBlocked []string, frozen, current policy.Effective) error {
	// The first version cannot run both versions of changed checks. Refuse
	// paths from either branch's definitions, including the CI gate itself.
	patterns := append(slices.Clone(protected), targetBlocked...)
	patterns = append(patterns, frozen.EpicBlockedPaths()...)
	patterns = append(patterns, current.EpicBlockedPaths()...)
	slices.Sort(patterns)
	patterns = slices.Compact(patterns)
	globs := make([]pathglob.Glob, 0, len(patterns))
	for _, pattern := range patterns {
		glob, err := pathglob.Compile(pattern)
		if err != nil {
			return err
		}
		globs = append(globs, glob)
	}
	for _, path := range paths {
		if !pathglob.ValidPath(path) {
			return fmt.Errorf("cannot establish protection of unsupported changed path %q", path)
		}
		for i, glob := range globs {
			if glob.Match(path) {
				return fmt.Errorf("epic merge changes protected path %q (matches %s)", path, patterns[i])
			}
		}
	}
	return nil
}
