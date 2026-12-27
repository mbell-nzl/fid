package status

import (
	"fmt"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/mergerecord"
)

func (text textWriter) merged(result Result) []string {
	lines := []string{text.header("MERGED  " + result.mergedWindow)}
	for index, task := range result.Merged {
		if index > 0 {
			lines = append(lines, "")
		}
		right := ""
		if !task.Done {
			right = display.StateText(task.DoneState)
		}
		lines = append(lines, text.row(topIndent, display.SymbolSuccess, task.ID, task.Title, right, display.RoleMuted)...)
		parts := []string{task.Lane, fmt.Sprintf("PR #%d", task.PRNumber), "merged " + task.mergedAt.In(result.GeneratedAt.Location()).Format("2006-01-02 15:04")}
		if suffix := mergerecord.MergeSuffix(task.Attribution, task.Automatic); suffix != "" {
			parts = append(parts, "merged"+suffix)
		}
		judge := "no judge"
		if task.JudgeSealed {
			judge = "judge sealed"
		} else if task.JudgeCall != nil {
			comparison := "disagrees"
			if task.JudgeAgrees != nil && *task.JudgeAgrees {
				comparison = "agrees"
			}
			judge = "judge " + *task.JudgeCall + ", " + comparison
		}
		parts = append(parts, judge)
		if task.HoldCount == 1 {
			parts = append(parts, "held once")
		} else if task.HoldCount > 1 {
			parts = append(parts, fmt.Sprintf("held %d times", task.HoldCount))
		}
		if task.ReworkCount == 1 {
			parts = append(parts, "1 rework")
		} else if task.ReworkCount > 1 {
			parts = append(parts, fmt.Sprintf("%d reworks", task.ReworkCount))
		}
		if task.Tokens != nil {
			parts = append(parts, roundedTokens(*task.Tokens)+" tokens")
		}
		for _, line := range display.Wrap(cli.EscapeControlText(strings.Join(parts, " · ")), text.rowWidth-len(taskIndent), text.rowWidth-len(taskIndent)) {
			lines = append(lines, taskIndent+line)
		}
	}
	return lines
}

func roundedTokens(tokens int64) string {
	switch {
	case tokens >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(tokens)/1_000_000)
	case tokens >= 1_000:
		return fmt.Sprintf("%.0fK", float64(tokens)/1_000)
	default:
		return fmt.Sprint(tokens)
	}
}
