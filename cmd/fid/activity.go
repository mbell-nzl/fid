package main

import (
	"fmt"
	"io"
	"strings"
	"time"

	internalactivity "github.com/mbell-nzl/fid/internal/activity"
	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func newActivityCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "activity",
		Short: "Inspect the projected activity timeline.",
	}

	cmd.AddCommand(newActivityListCommand())
	return cmd
}

func newActivityListCommand() *cobra.Command {
	var (
		on        string
		since     string
		eventName string
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List projected activity entries.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderIssueReadError(cmd, jsonMode, "activity.list", err)
			}

			items, err := internalactivity.List(internalactivity.ListOptions{
				WorkspaceRoot: workspaceRoot,
				MigrationsFS:  fidmigrations.FS,
				On:            on,
				Since:         since,
				Event:         eventName,
			})
			if err != nil {
				return renderIssueReadError(cmd, jsonMode, "activity.list", err)
			}

			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "activity.list", map[string]any{"items": items}, nil)
			}
			environment := commandDisplayEnvironment(cmd)
			return writeHuman(cmd, environment, func(w io.Writer, renderer display.Renderer, width int) error {
				return writeActivityRows(w, items, environment.now(), renderer, width)
			})
		},
	}

	cmd.Flags().StringVar(&on, "on", "", "Filter to one entity reference, e.g. issue/FID-a1b2c3")
	cmd.Flags().StringVar(&since, "since", "", "Include entries on or after this timestamp")
	cmd.Flags().StringVar(&eventName, "event", "", "Filter by projected activity event name")
	return cmd
}

func writeActivityRows(w io.Writer, items []internalactivity.Entry, now time.Time, renderer display.Renderer, width int) error {
	if len(items) == 0 {
		_, err := fmt.Fprintln(w, strings.Join(renderer.Muted("No matching activity", width), "\n"))
		return err
	}
	clockWidth := 0
	for _, item := range items {
		clockWidth = max(clockWidth, display.VisibleWidth(cli.EscapeControlText(display.Clock(item.OccurredAt, now))))
	}
	indent := strings.Repeat(" ", clockWidth+2)
	for _, item := range items {
		clock := cli.EscapeControlText(display.Clock(item.OccurredAt, now))
		prefix := renderer.Colorize(display.RoleMuted, display.PadRight(clock, clockWidth)+"  ")
		event := cli.EscapeControlText(strings.ReplaceAll(item.Event, "-", " "))
		for _, line := range display.Wrap(event, width-len(indent), width-len(indent)) {
			if _, err := fmt.Fprintln(w, prefix+line); err != nil {
				return err
			}
			prefix = indent
		}
	}
	return nil
}

func init() {
	rootFlagCapabilities["activity list"] = rootFlagCapability{Project: true, JSON: true}
}
