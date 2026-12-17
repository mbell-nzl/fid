package display

import (
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
)

// Receipt is one successful write's summary, without a trailing newline.
// The caller supplies a capitalised past-tense verb and any useful result;
// an absent ID or result leaves out its separator. IDs keep their own role.
// Receipts never cut values or add routine next steps.
func (r Renderer) Receipt(verb, id, result string) string {
	text := string(SymbolSuccess) + " " + cli.EscapeControlText(verb)
	if id != "" {
		text = r.Colorize(RoleSuccess, text+" ") + r.Colorize(RoleID, cli.EscapeControlText(id))
	} else {
		text = r.Colorize(RoleSuccess, text)
	}
	if result != "" {
		text += r.Colorize(RoleSuccess, " · "+cli.EscapeControlText(result))
	}
	return text
}

// Warning wraps a warning summary, with continuations under its text.
// Width includes the symbol. Optional keep values are raw literal spans,
// such as structured paths with spaces; they are escaped with the summary.
// Callers may indent the returned lines to place them inside a box.
func (r Renderer) Warning(summary string, width int, keep ...string) []string {
	return r.proseLines(RoleWarning, string(SymbolWarning)+" ", "  ", summary, width, keep...)
}

// Muted wraps an empty-list or declined-confirmation message with ○.
// Callers supply the message, including "cancelled; nothing recorded" for
// a declined confirmation. Width and raw keep spans work as in Warning.
func (r Renderer) Muted(summary string, width int, keep ...string) []string {
	return r.proseLines(RoleMuted, string(SymbolUnstarted)+" ", "  ", summary, width, keep...)
}

// RefusalSummary renders only the summary part of a refusal. The command
// boundary composes this, RefusalReason and any NextStep from cli's plain
// failure parts, preserving their message/reason budgets before rendering.
// These display helpers wrap without imposing another budget.
func (r Renderer) RefusalSummary(summary string, width int, keep ...string) []string {
	return r.proseLines(RoleError, string(SymbolError)+" error: ", "         ", summary, width, keep...)
}

// RefusalReason renders the indented typed reason and optional evidence.
// Code and evidence are plain text, already bounded by the failure producer.
func (r Renderer) RefusalReason(code, evidence string, width int, keep ...string) []string {
	text := code
	if evidence != "" {
		text += "; " + evidence
	}
	return r.proseLines(RoleError, "  reason: ", "          ", text, width, keep...)
}

// NextStep indents an independent action beneath its item. Prose wraps at
// words; a fid command uses shell continuations and keeps flags with values.
// Continuations align under the action text. Keep spans are raw literals,
// including quotes when those are part of a shell argument. The caller
// supplies the item's role (or RoleNormal) and omits unknown actions.
func (r Renderer) NextStep(role Role, action string, width int, keep ...string) []string {
	text, literals := escapedLineText(action, keep)
	parts := Wrap(text, width-4, width-4, literals...)
	if strings.HasPrefix(text, "fid ") {
		parts = WrapCommand(text, width-4, width-4, literals...)
	}
	return r.prefixedLines(role, "  "+string(SymbolNext)+" ", "    ", parts)
}

func (r Renderer) proseLines(role Role, first, rest, text string, width int, keep ...string) []string {
	text, literals := escapedLineText(text, keep)
	return r.prefixedLines(role, first, rest, Wrap(text, width-VisibleWidth(first), width-VisibleWidth(rest), literals...))
}

func (r Renderer) prefixedLines(role Role, first, rest string, parts []string) []string {
	lines := make([]string, len(parts))
	for index, part := range parts {
		prefix := rest
		if index == 0 {
			prefix = first
		}
		lines[index] = r.Colorize(role, prefix+part)
	}
	return lines
}

func escapedLineText(text string, keep []string) (string, []string) {
	literals := make([]string, len(keep))
	for index, literal := range keep {
		literals[index] = cli.EscapeControlText(literal)
	}
	return cli.EscapeControlText(text), literals
}
