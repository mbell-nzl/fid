package display

import (
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
)

// ReferenceRow describes an issue reference. Prefix may contain renderer colour
// codes; ID, Title, Right and Note are caller text and are escaped before
// layout. Note is an optional short annotation beneath the title.
type ReferenceRow struct {
	Prefix           string
	Symbol           Symbol
	SymbolRole       Role
	ID, Title, Right string
	Note             string
	IDWidth, Width   int
	RightRole        Role
}

// ReferenceRow lays out a symbol, padded ID and title, with Right flush to
// Width. Titles wrap under themselves without splitting escapes. If Right
// leaves fewer than ten title columns, it wraps beneath the title, each line
// still flush right.
// The optional keep values are escaped literal spans in Right, such as paths
// with spaces, that stay whole when wrapping.
func (r Renderer) ReferenceRow(row ReferenceRow, keep ...string) []string {
	return r.referenceRow(row, "", keep...)
}

// TaskReferenceRow reserves space beside the ID for its lane before wrapping
// the title and verdict. Assured stands out even when colour is disabled.
func (r Renderer) TaskReferenceRow(row ReferenceRow, lane *string, keep ...string) []string {
	label, role := "[no lane]", RoleMuted
	if lane != nil {
		label, role = "["+cli.EscapeControlText(*lane)+"]", RoleNormal
		if *lane == "assured" {
			label, role = "[ASSURED]", RoleWarning
		}
	}
	return r.referenceRow(row, r.Colorize(role, label)+strings.Repeat(" ", max(len("[standard]")-VisibleWidth(label), 0))+"  ", keep...)
}

func (r Renderer) referenceRow(row ReferenceRow, lane string, keep ...string) []string {
	id, right := cli.EscapeControlText(row.ID), cli.EscapeControlText(row.Right)
	line := row.Prefix + r.Colorize(row.SymbolRole, string(row.Symbol)) + " " + r.Colorize(RoleID, id) +
		strings.Repeat(" ", max(row.IDWidth-len([]rune(id)), 0)) + "  " + lane
	width := row.Width - VisibleWidth(line)
	first := width - 2 - VisibleWidth(right)
	beside := right != "" && first >= 10
	if !beside {
		first = width
	}
	titles := WrapTitle(row.Title, first, width)
	if beside {
		titles[0] += strings.Repeat(" ", first-VisibleWidth(titles[0])+2) + r.Colorize(row.RightRole, right)
	}
	continuation := strings.Repeat(" ", VisibleWidth(line))
	lines := r.prefixedLines(RoleNormal, line, continuation, titles)
	if row.Note != "" {
		lines = append(lines, continuation+r.Colorize(RoleMuted, cli.EscapeControlText(row.Note)))
	}
	if right != "" && !beside {
		for _, part := range Wrap(right, row.Width, row.Width, keep...) {
			lines = append(lines, strings.Repeat(" ", max(row.Width-VisibleWidth(part), 0))+r.Colorize(row.RightRole, part))
		}
	}
	return lines
}
