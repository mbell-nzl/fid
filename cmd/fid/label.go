package main

import (
	"fmt"
	"io"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/labels"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func newLabelCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "label",
		Short: "Manage labels",
	}

	cmd.AddCommand(newLabelAddCommand())
	cmd.AddCommand(newLabelListCommand())
	return cmd
}

func newLabelAddCommand() *cobra.Command {
	var (
		actor       string
		key         string
		colour      string
		description string
	)

	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Create a label",
		Args:  canonicalExactArgs("label.add", 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, flag := range []string{"actor", "idempotency-key"} {
				if err := requireCanonicalFlag(cmd, "label.add", flag); err != nil {
					return err
				}
			}
			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderLabelError(cmd, "label.add", err)
			}

			result, err := labels.Add(labels.AddOptions{
				WorkspaceRoot:  workspaceRoot,
				MigrationsFS:   fidmigrations.FS,
				Name:           args[0],
				Colour:         optionalStringFlag(cmd, "colour", colour),
				Description:    optionalStringFlag(cmd, "description", description),
				Actor:          actor,
				IdempotencyKey: key,
			})
			if err != nil {
				return renderLabelError(cmd, "label.add", err)
			}
			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "label.add", map[string]any{"label": result.Label, "idempotency_key": result.IdempotencyKey, "replayed": result.Replayed}, &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt})
			}
			return writeIssueReceipt(cmd, "Created label", "", fmt.Sprintf("%q", result.Label.Name), display.RoleLabel)
		},
	}

	cmd.Flags().StringVar(&colour, "colour", "", "Set the label colour")
	cmd.Flags().StringVar(&description, "description", "", "Set the label description")
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the change to this actor")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Use this idempotency key")
	cmd.SetFlagErrorFunc(canonicalFlagError("label.add"))
	return cmd
}

func optionalStringFlag(cmd *cobra.Command, name, value string) *string {
	if !cmd.Flags().Changed(name) {
		return nil
	}
	return &value
}

func newLabelListCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List labels",
		Args:  canonicalNoArgs("label.list"),
		RunE: func(cmd *cobra.Command, args []string) error {
			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderLabelError(cmd, "label.list", err)
			}

			items, err := labels.List(labels.ListOptions{
				WorkspaceRoot: workspaceRoot,
				MigrationsFS:  fidmigrations.FS,
			})
			if err != nil {
				return renderLabelError(cmd, "label.list", err)
			}
			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "label.list", map[string]any{"labels": items, "count": len(items)}, nil)
			}
			return writeHuman(cmd, commandDisplayEnvironment(cmd), func(w io.Writer, r display.Renderer, width int) error {
				if len(items) == 0 {
					_, err := fmt.Fprintln(w, r.Muted("No labels", width)[0])
					return err
				}
				for _, item := range items {
					for index, part := range display.Wrap(cli.EscapeControlText(item.Name), width, width-2) {
						indent := ""
						if index > 0 {
							indent = "  "
						}
						if _, err := fmt.Fprintln(w, indent+r.Colorize(display.RoleLabel, part)); err != nil {
							return err
						}
					}
				}
				return nil
			})
		},
	}
	cmd.SetFlagErrorFunc(canonicalFlagError("label.list"))

	return cmd
}

func init() {
	rootFlagCapabilities["label add"] = rootFlagCapability{Project: true, JSON: true}
	rootFlagCapabilities["label list"] = rootFlagCapability{Project: true, JSON: true}
}
