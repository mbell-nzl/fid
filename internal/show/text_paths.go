package show

import "github.com/mbell-nzl/fid/internal/cli"

// wrappingPaths retains typed paths through prose layout, after the same
// escaping as their surrounding text. Free-form prose is not parsed for paths.
func (result Result) wrappingPaths() []string {
	paths := []string{}
	if result.Issue.SpecMDPath != nil {
		paths = append(paths, *result.Issue.SpecMDPath)
	}
	if result.Working != nil {
		paths = append(paths, result.Working.Worktree)
	}
	if result.Kept != nil {
		paths = append(paths, result.Kept.Worktree)
	}
	if h := result.Handoff; h != nil && h.Floor != nil && len(h.Floor.Paths) > 0 {
		paths = append(paths, h.Floor.Paths[0])
	}
	if result.EpicPlan != nil {
		for _, validation := range result.EpicPlan.Validations {
			paths = append(paths, validation.Recipe)
		}
	}
	for index, path := range paths {
		paths[index] = cli.EscapeControlText(path)
	}
	return paths
}
