package display

import (
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
)

// ReferenceRow describes an issue reference. Prefix may contain renderer colour
// codes; ID, Title and Right are caller text and are escaped before layout.
type ReferenceRow struct {
	Prefix           string
	Symbol           Symbol
	SymbolRole       Role
	ID, Title, Right string
	IDWidth, Width   int
	RightRole        Role
}

// ReferenceRow lays out a symbol, padded ID and title, with Right flush to
// Width. Titles are cut without splitting escapes. If Right leaves fewer than
// ten title columns, it wraps beneath the title, each line still flush right.
// The optional keep values are escaped literal spans in Right, such as paths
// with spaces, that stay whole when wrapping.
func (r Renderer) ReferenceRow(row ReferenceRow, keep ...string) []string {
	id, title, right := cli.EscapeControlText(row.ID), cli.EscapeControlText(row.Title), cli.EscapeControlText(row.Right)
	line := row.Prefix + r.Colorize(row.SymbolRole, string(row.Symbol)) + " " + r.Colorize(RoleID, id) +
		strings.Repeat(" ", max(row.IDWidth-len([]rune(id)), 0)) + "  "
	width := row.Width - VisibleWidth(line)
	rightWidth := VisibleWidth(right)
	switch {
	case right == "":
		return []string{line + cli.CutEscapedText(title, width)}
	case width-2-rightWidth >= 10:
		return []string{line + PadRight(cli.CutEscapedText(title, width-2-rightWidth), width-2-rightWidth) + "  " + r.Colorize(row.RightRole, right)}
	}
	lines := []string{line + cli.CutEscapedText(title, width)}
	for _, part := range Wrap(right, row.Width, row.Width, keep...) {
		lines = append(lines, strings.Repeat(" ", max(row.Width-VisibleWidth(part), 0))+r.Colorize(row.RightRole, part))
	}
	return lines
}
