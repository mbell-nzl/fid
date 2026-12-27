package main

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/usagereport"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func newUsageReportCommand() *cobra.Command {
	var filters usagereport.Filters
	cmd := &cobra.Command{Use: "report", Short: "Compare completed tasks' recorded token usage", Long: "Compare completed tasks with recorded usage, offline. Dates select the UTC completion day, inclusive. Fresh tokens are uncached input plus output.", RunE: func(cmd *cobra.Command, _ []string) error {
		if err := filters.Validate(); err != nil {
			return renderUsageReportError(cmd, err)
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return renderUsageReportError(cmd, err)
		}
		result, err := usagereport.Read(usagereport.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, Filters: filters})
		if err != nil {
			return renderUsageReportError(cmd, err)
		}
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "usage.report", map[string]any{"filters": result.Filters, "tasks": result.Tasks, "summary": result.Summary}, nil)
		}
		return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout()).write(func(w io.Writer, renderer display.Renderer, width int) error {
			return writeUsageReport(w, result, renderer, width)
		})
	}}
	cmd.Flags().StringVar(&filters.Epic, "epic", "", "Include tasks belonging to this epic")
	cmd.Flags().StringVar(&filters.Since, "since", "", "Include completions from this UTC date (YYYY-MM-DD)")
	cmd.Flags().StringVar(&filters.Until, "until", "", "Include completions through this UTC date (YYYY-MM-DD)")
	return cmd
}

func renderUsageReportError(cmd *cobra.Command, err error) error {
	var input *usagereport.InputError
	if errors.As(err, &input) {
		return writeGrammarFailure(cmd, "usage.report", cli.CodeInvalidArgument, input.Message, map[string]any{"argument": input.Argument, "value": nil, "allowed": []string{"YYYY-MM-DD; since <= until"}})
	}
	jsonMode, readErr := readJSONMode(cmd)
	if readErr != nil {
		return readErr
	}
	return renderIssueReadError(cmd, jsonMode, "usage.report", err)
}

func writeUsageReport(w io.Writer, result usagereport.Result, renderer display.Renderer, width int) error {
	lines := []string{"Token usage · completed tasks", "Tokens: fresh = uncached input + output; total includes cache reads and writes.", ""}
	if len(result.Tasks) == 0 {
		lines = append(lines, "No matching completed tasks with usage")
	}
	for _, task := range result.Tasks {
		lane := usageReportLabel(task.Lane, "unknown lane")
		if suffix := mergerecord.MergeSuffix(task.Attribution, task.Automatic); suffix != "" {
			lane += " · merged" + suffix
		}
		lines = append(lines, task.ID+" · "+lane+" · "+task.CompletedAt, "  "+usageReportCounts(task.Usage))
		for i, groups := range []map[string]usagereport.Usage{task.ByRole, task.ByModel, task.ByTool} {
			keys := make([]string, 0, len(groups))
			for key := range groups {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				label := usageReportLabel(key, "unknown model")
				if key == "judge.judge" && i == 0 {
					label = "judge"
				}
				lines = append(lines, "  "+[]string{"role", "model", "tool"}[i]+" "+label+": "+usageReportCounts(groups[key]))
			}
		}
		lines = append(lines, "")
	}
	lines = append(lines, "Median tokens per task")
	for _, lane := range []string{"routine", "standard", "assured", ""} {
		if group, ok := result.Summary.ByLane[lane]; ok {
			lines = append(lines, usageReportComparison(usageReportLabel(lane, "unknown lane"), group))
		}
	}
	lines = append(lines, usageReportComparison("all", result.Summary.All))
	for _, line := range lines {
		for index, wrapped := range display.Wrap(cli.EscapeControlText(line), width, width-2) {
			if index > 0 {
				wrapped = "  " + wrapped
			}
			if _, err := fmt.Fprintln(w, renderer.Colorize(display.RoleNormal, wrapped)); err != nil {
				return err
			}
		}
	}
	return nil
}

func usageReportLabel(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func usageReportCounts(u usagereport.Usage) string {
	sessionWord := "sessions"
	if u.Sessions == 1 {
		sessionWord = "session"
	}
	return fmt.Sprintf("%d %s · fresh %d · cache reads %d · total %d", u.Sessions, sessionWord, u.Fresh, u.CacheRead, u.Total)
}

func usageReportComparison(label string, c usagereport.Comparison) string {
	fresh, total := "—", "—"
	if c.MedianFresh != nil {
		fresh = c.MedianFresh.String()
	}
	if c.MedianTotal != nil {
		total = c.MedianTotal.String()
	}
	return strings.Join([]string{"  " + label, fmt.Sprintf("%d tasks", c.Tasks), "fresh " + fresh, "total " + total}, " · ")
}
