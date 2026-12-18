package main

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/issues"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func newIssueLabelCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "label",
		Short: "Manage issue labels",
	}

	cmd.AddCommand(newIssueLabelAddCommand())
	cmd.AddCommand(newIssueLabelRemoveCommand())
	return cmd
}

func newIssueLabelAddCommand() *cobra.Command {
	var actor, key string

	cmd := &cobra.Command{
		Use:   "add <issue-id> <label>",
		Short: "Add one label to an issue without replacing the rest",
		Args:  canonicalExactArgs("issue.label.add", 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, flag := range []string{"actor", "idempotency-key"} {
				if err := requireCanonicalFlag(cmd, "issue.label.add", flag); err != nil {
					return err
				}
			}
			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderIssueMutationError(cmd, "issue.label.add", args[0], err)
			}

			result, err := issues.AddLabel(issues.AddLabelOptions{
				WorkspaceRoot:  workspaceRoot,
				MigrationsFS:   fidmigrations.FS,
				IssueID:        args[0],
				Label:          args[1],
				Actor:          actor,
				IdempotencyKey: key,
			})
			if err != nil {
				return renderIssueMutationError(cmd, "issue.label.add", args[0], err)
			}
			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "issue.label.add", map[string]any{"issue_id": result.IssueID, "label": result.Label, "issue_revision": result.IssueRevision, "idempotency_key": result.IdempotencyKey, "replayed": result.Replayed}, &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt})
			}
			return writeIssueReceipt(cmd, "Added label", result.IssueID, fmt.Sprintf("%q", result.Label), display.RoleLabel)
		},
	}

	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the change to this actor")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Use this idempotency key")
	cmd.SetFlagErrorFunc(canonicalFlagError("issue.label.add"))
	return cmd
}

func newIssueLabelRemoveCommand() *cobra.Command {
	var actor, key string

	cmd := &cobra.Command{
		Use:   "remove <issue-id> <label>",
		Short: "Remove one label from an issue without changing the rest",
		Args:  canonicalExactArgs("issue.label.remove", 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, flag := range []string{"actor", "idempotency-key"} {
				if err := requireCanonicalFlag(cmd, "issue.label.remove", flag); err != nil {
					return err
				}
			}
			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderIssueMutationError(cmd, "issue.label.remove", args[0], err)
			}

			result, err := issues.RemoveLabel(issues.RemoveLabelOptions{
				WorkspaceRoot:  workspaceRoot,
				MigrationsFS:   fidmigrations.FS,
				IssueID:        args[0],
				Label:          args[1],
				Actor:          actor,
				IdempotencyKey: key,
			})
			if err != nil {
				return renderIssueMutationError(cmd, "issue.label.remove", args[0], err)
			}
			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "issue.label.remove", map[string]any{"issue_id": result.IssueID, "label": result.Label, "issue_revision": result.IssueRevision, "idempotency_key": result.IdempotencyKey, "replayed": result.Replayed}, &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt})
			}
			return writeIssueReceipt(cmd, "Removed label", result.IssueID, fmt.Sprintf("%q", result.Label), display.RoleLabel)
		},
	}

	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the change to this actor")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Use this idempotency key")
	cmd.SetFlagErrorFunc(canonicalFlagError("issue.label.remove"))
	return cmd
}

func init() {
	rootFlagCapabilities["issue label add"] = rootFlagCapability{Project: true, JSON: true}
	rootFlagCapabilities["issue label remove"] = rootFlagCapability{Project: true, JSON: true}
}
