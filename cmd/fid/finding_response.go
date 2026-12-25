package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	for _, leaf := range []string{"finding answer", "finding defer"} {
		rootFlagCapabilities[leaf] = rootFlagCapability{Project: true, JSON: true}
	}
}

func newFindingResponseCommand(deferFinding bool) *cobra.Command {
	o := reviewwork.ResponseOptions{Defer: deferFinding}
	var summary issueSummaryFlag
	verb, flag := "answer", "text"
	if deferFinding {
		verb, flag = "defer", "title"
	}
	operation := "finding." + verb
	cmd := &cobra.Command{Use: verb + " <finding>", Short: "Record a builder's or person's finding response", Args: canonicalExactArgs(operation, 1), RunE: func(cmd *cobra.Command, args []string) error {
		for _, required := range []string{"actor", flag} {
			if err := requireCanonicalFlag(cmd, operation, required); err != nil {
				return err
			}
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return reviewFailure(cmd, operation, err, "")
		}
		o.WorkspaceRoot, o.MigrationsFS, o.FindingID, o.Clock = root, fidmigrations.FS, args[0], commandDisplayEnvironment(cmd).now
		if deferFinding {
			o.Summary = issueCreateOptionalString(cmd, "summary", string(summary))
		}
		result, err := reviewwork.Respond(o)
		if err != nil {
			return reviewFailure(cmd, operation, err, "")
		}
		postFindingResponse(cmd, root, args[0])
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), operation, map[string]any{"response": result.Response}, &cli.Event{ID: result.EventID, OccurredAt: result.Response.At})
		}
		if d := result.Response.DeferredTask; d != nil {
			return writeFindingDeferral(cmd, args[0], d.ID, d.Title)
		}
		return writePersonReceipt(cmd, "Answered", args[0], result.Response.Text, nil)
	}}
	cmd.Flags().StringVar(&o.Actor, "actor", "", "Attribute the response to this builder or person")
	if deferFinding {
		cmd.Flags().StringVar(&o.Title, "title", "", "Set the discovered task's title")
		cmd.Flags().Var(&summary, "summary", "Set the discovered task's summary")
		cmd.Flags().StringVar(&o.EpicID, "epic", "", "Set the discovered task's epic (defaults to the reviewed task's epic)")
		cmd.Flags().StringVar(&o.Lane, "lane", "", "Set the discovered task's lane (at least Standard)")
	} else {
		cmd.Flags().StringVar(&o.Text, "text", "", "Answer the finding with this text")
	}
	return cmd
}

func writeFindingDeferral(cmd *cobra.Command, finding, task, title string) error {
	plain := display.Renderer{}
	text := plain.Receipt("Deferred", finding, "") + " → " + cli.EscapeControlText(task) + " · " + cli.EscapeControlText(fmt.Sprintf("%q", title))
	ids := []string{cli.EscapeControlText(finding), cli.EscapeControlText(task)}
	return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout()).write(func(w io.Writer, r display.Renderer, width int) error {
		for index, part := range display.Wrap(text, width, width-2, ids...) {
			line := ""
			for _, id := range ids {
				if before, after, found := strings.Cut(part, id); found {
					line += r.Colorize(display.RoleSuccess, before) + r.Colorize(display.RoleID, id)
					part = after
				}
			}
			line += r.Colorize(display.RoleSuccess, part)
			if index > 0 {
				line = "  " + line
			}
			if _, err := fmt.Fprintln(w, line); err != nil {
				return err
			}
		}
		return nil
	})
}
