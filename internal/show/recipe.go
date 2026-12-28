package show

import (
	"strings"
	"unicode/utf8"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/policy"
)

func readRecipe(root, path string) RecipeContent {
	unavailable := func(reason string) RecipeContent { return RecipeContent{Error: &reason} }
	source, err := policy.DefaultSource(root)
	if err != nil {
		return unavailable(err.Error())
	}
	document, data, err := epicplan.ReadDocumentContent(root, source.Commit, path)
	if err != nil {
		return unavailable(err.Error())
	}
	if document.Missing {
		return unavailable("not a regular file in the default-branch commit")
	}
	if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return unavailable("not readable as text")
	}
	text := string(data)
	return RecipeContent{Text: &text}
}
