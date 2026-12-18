package main

import (
	"fmt"
	"io"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/links"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func newLinkCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "link",
		Short: "Manage typed links",
	}

	cmd.AddCommand(newLinkAddCommand())
	cmd.AddCommand(newLinkListCommand())
	cmd.AddCommand(newLinkRemoveCommand())
	return cmd
}

func newLinkAddCommand() *cobra.Command {
	var actor, key, fromType, toType string

	cmd := &cobra.Command{
		Use:   "add <from-id> <relation> <to-id>",
		Short: "Add a typed link and its inverse",
		Args:  canonicalExactArgs("link.add", 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, flag := range []string{"actor", "idempotency-key"} {
				if err := requireCanonicalFlag(cmd, "link.add", flag); err != nil {
					return err
				}
			}
			if err := requireCanonicalFlag(cmd, "link.add", "from-type"); err != nil {
				return err
			}
			if err := requireCanonicalFlag(cmd, "link.add", "to-type"); err != nil {
				return err
			}
			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderLinkError(cmd, "link.add", err)
			}

			result, err := links.Add(links.AddOptions{
				WorkspaceRoot:  workspaceRoot,
				MigrationsFS:   fidmigrations.FS,
				FromType:       fromType,
				FromID:         args[0],
				Relation:       args[1],
				ToType:         toType,
				ToID:           args[2],
				Actor:          actor,
				IdempotencyKey: key,
			})
			if err != nil {
				return renderLinkError(cmd, "link.add", err)
			}

			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "link.add", map[string]any{
					"link":            result.Declared,
					"issue_revisions": result.IssueRevisions,
					"idempotency_key": result.IdempotencyKey,
					"replayed":        result.Replayed,
				}, &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt})
			}
			return writeLinkReceipt(cmd, "Linked", "inverse:", result.Declared, result.Inverse)
		},
	}

	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the change to this actor")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Use this idempotency key")
	cmd.Flags().StringVar(&fromType, "from-type", "", "Specify the source endpoint type")
	cmd.Flags().StringVar(&toType, "to-type", "", "Specify the destination endpoint type")
	cmd.SetFlagErrorFunc(canonicalFlagError("link.add"))
	return cmd
}

func newLinkRemoveCommand() *cobra.Command {
	var actor, key, fromType, toType string

	cmd := &cobra.Command{
		Use:   "remove <from-id> <relation> <to-id>",
		Short: "Remove a typed link and its inverse",
		Args:  canonicalExactArgs("link.remove", 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, flag := range []string{"actor", "idempotency-key"} {
				if err := requireCanonicalFlag(cmd, "link.remove", flag); err != nil {
					return err
				}
			}
			if err := requireCanonicalFlag(cmd, "link.remove", "from-type"); err != nil {
				return err
			}
			if err := requireCanonicalFlag(cmd, "link.remove", "to-type"); err != nil {
				return err
			}
			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderLinkError(cmd, "link.remove", err)
			}

			result, err := links.Remove(links.RemoveOptions{
				WorkspaceRoot:  workspaceRoot,
				MigrationsFS:   fidmigrations.FS,
				FromType:       fromType,
				FromID:         args[0],
				Relation:       args[1],
				ToType:         toType,
				ToID:           args[2],
				Actor:          actor,
				IdempotencyKey: key,
			})
			if err != nil {
				return renderLinkError(cmd, "link.remove", err)
			}

			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "link.remove", map[string]any{
					"link":            result.Declared,
					"issue_revisions": result.IssueRevisions,
					"idempotency_key": result.IdempotencyKey,
					"replayed":        result.Replayed,
				}, &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt})
			}
			return writeLinkReceipt(cmd, "Removed link", "inverse removed:", result.Declared, result.Inverse)
		},
	}

	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the change to this actor")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Use this idempotency key")
	cmd.Flags().StringVar(&fromType, "from-type", "", "Specify the source endpoint type")
	cmd.Flags().StringVar(&toType, "to-type", "", "Specify the destination endpoint type")
	cmd.SetFlagErrorFunc(canonicalFlagError("link.remove"))
	return cmd
}

func newLinkListCommand() *cobra.Command {
	var entityType string

	cmd := &cobra.Command{
		Use:   "list <id>",
		Short: "List outgoing and incoming links for an entity",
		Args:  canonicalExactArgs("link.list", 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireCanonicalFlag(cmd, "link.list", "type"); err != nil {
				return err
			}
			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderLinkError(cmd, "link.list", err)
			}

			items, err := links.List(links.ListOptions{
				WorkspaceRoot: workspaceRoot,
				MigrationsFS:  fidmigrations.FS,
				EntityType:    entityType,
				EntityID:      args[0],
			})
			if err != nil {
				return renderLinkError(cmd, "link.list", err)
			}

			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "link.list", map[string]any{
					"entity_type": entityType,
					"entity_id":   args[0],
					"links":       items,
					"count":       len(items),
				}, nil)
			}
			return writeHuman(cmd, commandDisplayEnvironment(cmd), func(w io.Writer, r display.Renderer, width int) error {
				return writeLinkRows(w, items, r, width)
			})
		},
	}

	cmd.Flags().StringVar(&entityType, "type", "", "Specify the linked entity type")
	cmd.SetFlagErrorFunc(canonicalFlagError("link.list"))
	return cmd
}

func writeLinkReceipt(cmd *cobra.Command, verb, inverseLabel string, declared, inverse links.Link) error {
	return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout()).write(func(w io.Writer, r display.Renderer, width int) error {
		id := func(value string) string { return r.Colorize(display.RoleID, cli.EscapeControlText(value)) }
		header := r.Receipt(verb, declared.FromID, "")
		label := r.Colorize(display.RoleLabel, inverseLabel)
		summary := header + " " + r.Colorize(display.RoleSuccess, "·") + " " + r.Colorize(display.RoleSuccess, cli.EscapeControlText(declared.Relation)) + " " + id(declared.ToID)
		detail := label + " " + id(inverse.FromID) + " " + cli.EscapeControlText(inverse.Relation) + " " + id(inverse.ToID)
		// Each coloured span is a whole token or a kept literal, so wrapping
		// cannot split a colour sequence or an endpoint containing spaces.
		keep := []string{header, label, id(declared.FromID), id(declared.ToID), id(inverse.FromID), id(inverse.ToID)}
		for index, text := range []string{summary, detail} {
			first := width
			if index > 0 {
				first -= 2
			}
			for part, line := range display.Wrap(text, first, width-2, keep...) {
				indent := ""
				if index > 0 || part > 0 {
					indent = "  "
				}
				if _, err := fmt.Fprintln(w, indent+line); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func writeLinkRows(w io.Writer, items []links.ListItem, r display.Renderer, width int) error {
	if len(items) == 0 {
		_, err := fmt.Fprintln(w, r.Muted("No links", width)[0])
		return err
	}
	directionWidth, relationWidth := 0, 0
	for _, item := range items {
		directionWidth = max(directionWidth, display.VisibleWidth(cli.EscapeControlText(item.Direction)))
		relationWidth = max(relationWidth, display.VisibleWidth(cli.EscapeControlText(item.Relation)))
	}
	for _, item := range items {
		direction := fmt.Sprintf("%-*s", directionWidth, cli.EscapeControlText(item.Direction))
		relation := fmt.Sprintf("%-*s", relationWidth, cli.EscapeControlText(item.Relation))
		id := r.Colorize(display.RoleID, cli.EscapeControlText(item.EntityID))
		text := r.Colorize(display.RoleMuted, direction) + "  " + relation + "  " + id
		for index, line := range display.Wrap(text, width, width-2, id) {
			indent := ""
			if index > 0 {
				indent = "  "
			}
			if _, err := fmt.Fprintln(w, indent+line); err != nil {
				return err
			}
		}
	}
	return nil
}

func init() {
	rootFlagCapabilities["link add"] = rootFlagCapability{Project: true, JSON: true}
	rootFlagCapabilities["link remove"] = rootFlagCapability{Project: true, JSON: true}
	rootFlagCapabilities["link list"] = rootFlagCapability{Project: true, JSON: true}
}
