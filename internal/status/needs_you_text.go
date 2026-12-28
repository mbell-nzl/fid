package status

import (
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
)

// needsYou separates the subject, reason and actions for text without changing
// the summaries or next_action strings consumed by JSON callers.
func (text textWriter) needsYou(result Result, item NeedsYouItem) []string {
	var lines []string
	reason := item.Summary
	switch {
	case item.Subject != nil:
		id := item.Subject.ID
		row := display.ReferenceRow{
			Prefix: topIndent, Symbol: display.SymbolError, SymbolRole: display.RoleError,
			ID: id, Title: result.titles[id], IDWidth: text.idWidth, Width: text.rowWidth,
		}
		if lane, task := result.lanes[id]; task {
			lines = text.renderer.TaskReferenceRow(row, lane)
		} else {
			lines = text.renderer.ReferenceRow(row)
		}
		reason = strings.TrimLeft(strings.TrimPrefix(reason, id), ":, ")
	case item.Kind == NeedsYouBackup:
		lines = []string{topIndent + text.renderer.Line(display.RoleError, display.SymbolError, "Backup")}
	default:
		lines = text.item(display.RoleError, display.SymbolError, item.Summary, nil)
		reason = ""
	}
	if reason != "" {
		for _, line := range display.Wrap(cli.EscapeControlText(reason), text.rowWidth-len(summaryIndent), text.rowWidth-len(summaryIndent), text.paths...) {
			lines = append(lines, summaryIndent+text.renderer.Colorize(display.RoleError, line))
		}
	}
	for _, action := range item.textActions() {
		lines = append(lines, text.nextStep(action)...)
	}
	return lines
}

func (item NeedsYouItem) textActions() []string {
	if item.NextAction == nil {
		return nil
	}
	switch item.Kind {
	case "accept", "rework-cap", "default-behind-cap":
		return strings.Split(*item.NextAction, " or ")
	case "default-conflict", "default-behind":
		if *item.NextAction == defaultReturnClaimAction {
			// The reason names the builder's worktree; this line is a command.
			return []string{"fid next --claim --actor <actor> --model <family>/<model>"}
		}
	case NeedsYouBackup:
		if setup, ok := strings.CutSuffix(*item.NextAction, ", then fid backup"); ok {
			return []string{setup, "fid backup"}
		}
	}
	return []string{*item.NextAction}
}
