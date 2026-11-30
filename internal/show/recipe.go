package show

import (
	"os"
	"os/exec"
	"strings"
	"unicode/utf8"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/policy"
)

func readRecipe(root, path string) RecipeContent {
	unavailable := func(reason string) RecipeContent { return RecipeContent{Error: &reason} }
	source, err := policy.DefaultSource(root)
	if err != nil {
		return unavailable(err.Error())
	}
	git := func(args ...string) ([]byte, error) {
		c := exec.Command("git", append([]string{"-C", root}, args...)...)
		c.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1")
		return c.Output()
	}
	entry, err := git("ls-tree", source.Commit, "--", ":(literal)"+path)
	if err != nil {
		return unavailable("cannot read default-branch commit")
	}
	if !strings.HasPrefix(string(entry), "100644 blob ") && !strings.HasPrefix(string(entry), "100755 blob ") {
		return unavailable("not a regular file in the default-branch commit")
	}
	data, err := git("cat-file", "blob", source.Commit+":"+path)
	if err != nil {
		return unavailable("cannot read recipe from the default-branch commit")
	}
	if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return unavailable("not readable as text")
	}
	text := string(data)
	return RecipeContent{Text: &text}
}

func (text textWriter) recipe(path string, recipe RecipeContent) []string {
	if recipe.Text == nil {
		// This diagnostic is deliberately one line, including for long paths.
		return []string{valueIndent + cli.EscapeControlText(path+": recipe unavailable: "+*recipe.Error)}
	}
	lines := strings.Split(strings.TrimSuffix(*recipe.Text, "\n"), "\n")
	for i, line := range lines {
		lines[i] = valueIndent + cli.EscapeControlText(line)
	}
	return lines
}
