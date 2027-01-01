package policy

import (
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/pathglob"
)

// EpicPathProblem finds the first unsupported or restricted changed path.
// A malformed pattern is unavailable evidence, rather than a path match.
func EpicPathProblem(paths, patterns []string) (string, error) {
	patterns = canonicalSet(patterns)
	globs := make([]pathglob.Glob, 0, len(patterns))
	for _, pattern := range patterns {
		glob, err := pathglob.Compile(pattern)
		if err != nil {
			return "", err
		}
		globs = append(globs, glob)
	}
	for _, path := range paths {
		if !pathglob.ValidPath(path) {
			return fmt.Sprintf("cannot establish protection of unsupported changed path %q", path), nil
		}
		for i, glob := range globs {
			if glob.Match(path) {
				return fmt.Sprintf("epic merge changes protected path %q (matches %s)", path, patterns[i]), nil
			}
		}
	}
	return "", nil
}

// JoinEpicPaths keeps each branch's restrictions, including older definitions.
func JoinEpicPaths(groups ...[]string) []string {
	return canonicalSet(slices.Concat(groups...))
}
