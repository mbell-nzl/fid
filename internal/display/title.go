package display

import (
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
)

// WrapTitle escapes a raw title and wraps it at spaces. A word too wide for
// its own line breaks across lines, with each escape kept whole. The first
// line may be narrower than the rest to leave room for a right-hand state.
func WrapTitle(title string, first, rest int) []string {
	escaped := cli.EscapeControlText(title)
	if VisibleWidth(escaped) <= first {
		return []string{escaped}
	}
	lines := []string{}
	line, width, spaces := "", first, 0
	for _, raw := range strings.Split(title, " ") {
		if raw == "" {
			spaces++
			continue
		}
		word := cli.EscapeControlText(raw)
		if line != "" && VisibleWidth(line)+spaces+VisibleWidth(word) > width {
			lines = append(lines, line)
			line, width = "", rest
		}
		switch {
		case line != "":
			line += strings.Repeat(" ", spaces) + word
		case VisibleWidth(word) <= width:
			line = word
		default:
			parts := cli.EscapeAndWrapWord(raw, width, rest)
			lines = append(lines, parts[:len(parts)-1]...)
			line = parts[len(parts)-1]
			if len(parts) > 1 {
				width = rest
			}
		}
		spaces = 1
	}
	return append(lines, line)
}
