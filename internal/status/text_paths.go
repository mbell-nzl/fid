package status

import (
	"path/filepath"

	"github.com/mbell-nzl/fid/internal/cli"
)

// wrappingPaths uses typed result fields rather than guessing where a path
// ends in a summary or next step. JSON retains its original strings.
func (result Result) wrappingPaths() []string {
	paths := []string{result.Backup.RecordPath}
	if result.Backup.UserConfigPath != nil {
		paths = append(paths, *result.Backup.UserConfigPath)
	}
	for _, entry := range result.entries {
		if entry.Working != nil {
			paths = append(paths, entry.Working.Worktree, filepath.Base(entry.Working.Worktree))
		}
		if entry.Kept != nil {
			paths = append(paths, entry.Kept.Worktree, filepath.Base(entry.Kept.Worktree))
		}
	}
	for _, wait := range result.WaitingChecks {
		paths = append(paths, wait.Worktree)
		for _, holder := range wait.Holders {
			paths = append(paths, holder.Worktree)
		}
	}
	for index, path := range paths {
		paths[index] = cli.EscapeControlText(path)
	}
	return paths
}
