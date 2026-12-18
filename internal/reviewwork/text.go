package reviewwork

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
)

// WriteText uses the same box, escaping and wrapping as status and show.
// The command resolves width from the destination terminal.
func WriteText(w io.Writer, task string, views []RoundView, renderer display.Renderer, now time.Time, width int) error {
	text := reviewText{renderer: renderer, width: width - 2}
	header := text.role(display.RoleHeader, "fid review") + " " + text.id(task)
	lines := []string{display.TopBorder(header, now.Format("2006-01-02"), width), ""}
	if len(views) == 0 {
		for _, line := range renderer.Muted("No reviews recorded", text.width-2) {
			lines = append(lines, "  "+line)
		}
	}
	for i, v := range views {
		if i > 0 {
			lines = append(lines, "")
		}
		if v.Stream == "judge" {
			// JudgeText is the visibility boundary for sealed shadow calls.
			lines = append(lines, text.prose("  ", cli.EscapeControlText(v.JudgeText()))...)
			continue
		}
		lines = append(lines, text.round(v)...)
		for _, f := range v.Findings {
			lines = append(lines, text.finding(f)...)
		}
	}
	lines = append(lines, display.BottomBorder(width))
	_, err := io.WriteString(w, strings.Join(lines, "\n")+"\n")
	return err
}

type reviewText struct {
	renderer display.Renderer
	width    int
}

// role escapes caller text before applying display roles or layout.
func (text reviewText) role(role display.Role, value string) string {
	return text.renderer.Colorize(role, cli.EscapeControlText(value))
}

func (text reviewText) id(value string) string { return text.role(display.RoleID, value) }

// prose accepts escaped, optionally coloured text and literal spans.
func (text reviewText) prose(indent, value string, keep ...string) []string {
	lines := display.Wrap(value, text.width-len(indent), text.width-len(indent), keep...)
	for i := range lines {
		lines[i] = indent + lines[i]
	}
	return lines
}

func (text reviewText) round(v RoundView) []string {
	state, stateRole := "stale", display.RoleMuted
	if v.Current {
		state, stateRole = "current", display.RoleSuccess
	}
	mark, verdictRole := display.SymbolSuccess, display.RoleSuccess
	if v.Verdict == "CHANGES" {
		mark, verdictRole = display.SymbolWarning, display.RoleWarning
	}
	model := text.id(v.Reviewer.Model)
	if v.Reviewer.Model == "" {
		model = text.role(display.RoleMuted, "unknown model")
	}
	// Wrapped headings continue beneath the text, after the state mark.
	heading := text.id(v.ID) + " · " + text.role(display.RoleNormal, v.Stream) + " · " + text.role(verdictRole, v.Verdict) + " · " + text.role(stateRole, state)
	lines := text.prose("    ", heading)
	lines[0] = "  " + text.role(verdictRole, string(mark)) + " " + strings.TrimPrefix(lines[0], "    ")
	lines = append(lines, text.prose("    ", text.id(v.Reviewer.Actor)+" · "+model+fmt.Sprintf(" · other model: %t", v.OtherModel))...)
	lines = append(lines, text.prose("    ", "Session "+text.id(v.Reviewer.SessionID)+" · profiles: "+text.role(display.RoleNormal, strings.Join(v.Profiles, ", ")))...)
	return append(lines, text.prose("    ", text.role(display.RoleNormal, v.Binding.Algorithm)+" "+text.id(v.Binding.Fingerprint))...)
}

func (text reviewText) finding(f FindingView) []string {
	severityRole := display.RoleMuted
	switch f.Severity {
	case "major":
		severityRole = display.RoleError
	case "minor":
		severityRole = display.RoleWarning
	}
	state, mark, stateRole := "open", display.SymbolStarted, severityRole
	if !f.Open {
		state, mark, stateRole = "closed", display.SymbolSuccess, display.RoleSuccess
	}
	heading := text.id(f.ID) + " · " + text.role(severityRole, f.Severity) + " · " + text.role(stateRole, state)
	lines := text.prose("      ", heading)
	lines[0] = "    " + text.role(stateRole, string(mark)) + " " + strings.TrimPrefix(lines[0], "      ")
	if c := f.Closure; c != nil {
		by := text.id(c.RoundID)
		if c.RoundID == "" {
			by = text.id(c.DecisionID)
			if c.DecisionID == "" {
				by = text.id(c.ResponseID) + " → " + text.id(c.DeferredTaskID)
			}
		}
		lines = append(lines, text.prose("      ", "By "+by+" · "+text.role(display.RoleNormal, c.Disposition)+" · "+text.role(display.RoleNormal, c.Reason))...)
	}
	for _, r := range f.Responses {
		if r.DeferredTask == nil {
			lines = append(lines, text.prose("      ", "Answer by "+text.id(r.Actor)+" · "+text.role(display.RoleNormal, r.Text))...)
		}
	}
	lines = append(lines, text.prose("      ", cli.EscapeControlText(f.Summary))...)
	if f.Location != nil {
		location := cli.EscapeControlText(fmt.Sprintf("%s:%d", f.Location.File, f.Location.Line))
		lines = append(lines, text.prose("      ", location, location)...)
	}
	return lines
}
