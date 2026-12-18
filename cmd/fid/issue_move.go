package main

import (
	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/issues"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() { rootFlagCapabilities["issue move"] = rootFlagCapability{Project: true, JSON: true} }

func newIssueMoveCommand() *cobra.Command {
	var o issues.MoveOptions
	var sequence int
	cmd := &cobra.Command{Use: "move <task>", Short: "Move a task to another epic, with a reason", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		for _, flag := range []string{"epic", "reason", "actor"} {
			if err := requireCanonicalFlag(cmd, "issue.move", flag); err != nil {
				return err
			}
		}
		root, err := issueMutationWorkspaceRoot(cmd)
		if err != nil {
			return renderIssueMutationError(cmd, "issue.move", args[0], err)
		}
		o.WorkspaceRoot, o.MigrationsFS, o.TaskID = root, fidmigrations.FS, args[0]
		o.Sequence = issueCreateOptionalInt(cmd, "sequence", sequence)
		result, err := issues.Move(o)
		if err != nil {
			return renderIssueMutationError(cmd, "issue.move", args[0], err)
		}
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "issue.move", map[string]any{"task_id": result.TaskID, "from_epic": result.FromEpic, "to_epic": result.ToEpic, "sequence": result.Sequence, "actor": result.Actor, "reason": result.Reason, "replayed": result.Replayed}, &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt})
		}
		return writeIssueReceipt(cmd, "Moved", result.TaskID, result.FromEpic+" → "+result.ToEpic+" · "+result.Actor+" · "+result.Reason, display.RoleSuccess)
	}}
	cmd.Flags().StringVar(&o.EpicID, "epic", "", "Move the task to this epic")
	cmd.Flags().StringVar(&o.Reason, "reason", "", "Explain why the task is moving")
	cmd.Flags().StringVar(&o.Actor, "actor", "", "Attribute the change to this actor")
	cmd.Flags().StringVar(&o.IdempotencyKey, "idempotency-key", "", "Use this idempotency key")
	cmd.Flags().IntVar(&sequence, "sequence", 0, "Set the position in a sequential target epic (default: next free)")
	cmd.SetFlagErrorFunc(issueMutationFlagError("issue.move"))
	return cmd
}
