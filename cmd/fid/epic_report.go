package main

import (
	"fmt"
	"io"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/epicwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["epic report"] = rootFlagCapability{Project: true, JSON: true}
}

func newEpicReportCommand() *cobra.Command {
	const op = "epic.report"
	return &cobra.Command{Use: "report <epic>", Short: "Show an epic's recorded evidence and gaps offline", RunE: func(cmd *cobra.Command, args []string) error {
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return renderIssueReadError(cmd, jsonMode, op, err)
		}
		report, err := epicwork.ReadReport(epicwork.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, EpicID: args[0]})
		if err != nil {
			return renderIssueReadError(cmd, jsonMode, op, err)
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), op, map[string]any{"epic_id": report.EpicID, "title": report.Title, "sections": report.Sections}, nil)
		}
		return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout()).write(func(w io.Writer, renderer display.Renderer, width int) error {
			return writeEpicReport(w, report, renderer, width)
		})
	}}
}

func writeEpicReport(w io.Writer, report epicwork.Report, renderer display.Renderer, width int) error {
	if _, err := fmt.Fprintln(w, display.TopBorder(renderer.Colorize(display.RoleHeader, "fid epic report"), renderer.Colorize(display.RoleID, cli.EscapeControlText(report.EpicID)), width)); err != nil {
		return err
	}
	for _, part := range display.WrapTitle(report.Title, width-4, width-4) {
		if _, err := fmt.Fprintln(w, "  "+renderer.Colorize(display.RoleHeader, part)); err != nil {
			return err
		}
	}
	for _, section := range report.Sections {
		if _, err := fmt.Fprintln(w, "\n  "+renderer.Colorize(display.RoleHeader, section.Heading)); err != nil {
			return err
		}
		for _, fact := range section.Facts {
			line := fact.Text
			if fact.TaskID != "" {
				line = fact.TaskID + " · " + line
			}
			keep := []string{fact.TaskID}
			for _, literal := range fact.Literals {
				keep = append(keep, cli.EscapeControlText(literal))
			}
			for i, part := range display.Wrap(cli.EscapeControlText(line), width-4, width-6, keep...) {
				indent := "  "
				if i > 0 {
					indent = "    "
				}
				if _, err := fmt.Fprintln(w, indent+part); err != nil {
					return err
				}
			}
		}
	}
	_, err := fmt.Fprintln(w, display.BottomBorder(width))
	return err
}
