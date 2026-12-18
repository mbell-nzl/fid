package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/holdwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() { rootFlagCapabilities["accept"] = rootFlagCapability{Project: true, JSON: true} }

func newAcceptCommand() *cobra.Command {
	var actor, reason string
	cmd := &cobra.Command{Use: "accept <issue>...", Short: "Accept discovered work as a person", Args: cobra.MinimumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		const operation = "task.accept"
		if err := requireCanonicalFlag(cmd, operation, "actor"); err != nil {
			return err
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return renderHoldFailure(cmd, operation, err)
		}
		decisions := []map[string]any{}
		for _, id := range args {
			result, err := holdwork.Accept(holdwork.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, TaskID: id, Actor: actor, Reason: reason, Clock: commandDisplayEnvironment(cmd).now})
			if err != nil {
				return renderHoldFailure(cmd, operation, err)
			}
			decisions = append(decisions, result.Fields)
		}
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), operation, map[string]any{"decisions": decisions}, nil)
		}
		for _, d := range decisions {
			id, decision := fmt.Sprint(d["issue_id"]), fmt.Sprint(d["decision_id"])
			if err := writePersonReceipt(cmd, "Accepted", id, "decision "+decision, []string{decision}); err != nil {
				return err
			}
		}
		return nil
	}}
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute acceptance to this person")
	cmd.Flags().StringVar(&reason, "reason", "", "Explain why the work is accepted")
	return cmd
}

// Person receipts use the shared layout and stream settings. Keep every
// structured ID/path whole, then apply roles to each wrapped line; acceptance
// additionally shows its decision ID. None of these write receipts page.
func writePersonReceipt(cmd *cobra.Command, verb, id, result string, extraIDs []string, paths ...string) error {
	text := (display.Renderer{}).Receipt(verb, id, result)
	ids := append([]string{id}, extraIDs...)
	for index, value := range ids {
		ids[index] = cli.EscapeControlText(value)
	}
	keep := append([]string{}, ids...)
	for _, path := range paths {
		keep = append(keep, cli.EscapeControlText(path))
	}
	return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout()).write(func(w io.Writer, r display.Renderer, width int) error {
		for index, part := range display.Wrap(text, width, width-2, keep...) {
			line := ""
			for _, identifier := range ids {
				if before, after, found := strings.Cut(part, identifier); found {
					line += r.Colorize(display.RoleSuccess, before) + r.Colorize(display.RoleID, identifier)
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
