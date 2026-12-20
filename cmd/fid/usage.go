package main

import (
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/usagework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["usage record"] = rootFlagCapability{Project: true, JSON: true}
	rootFlagCapabilities["usage report"] = rootFlagCapability{Project: true, JSON: true}
}
func newUsageCommand() *cobra.Command {
	var o usagework.Options
	cmd := &cobra.Command{Use: "usage", Short: "Record and compare agent session token usage"}
	record := &cobra.Command{Use: "record", Short: "Read tokens from a session's agent output", RunE: func(cmd *cobra.Command, _ []string) error {
		for _, flag := range []string{"hold", "actor", "tool", "tool-output", "idempotency-key"} {
			if err := requireCanonicalFlag(cmd, "usage.record", flag); err != nil {
				return err
			}
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return renderHoldFailure(cmd, "usage.record", err)
		}
		o.WorkspaceRoot, o.MigrationsFS, o.Clock = root, fidmigrations.FS, commandDisplayEnvironment(cmd).now
		result, event, err := usagework.Record(o)
		if err != nil {
			var input *usagework.InputError
			if errors.As(err, &input) {
				return writeGrammarFailure(cmd, "usage.record", cli.CodeInvalidArgument, input.Message, map[string]any{"argument": input.Argument, "value": nil, "allowed": []string{}})
			}
			return renderHoldFailure(cmd, "usage.record", err)
		}
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "usage.record", map[string]any{"usage": result.Usage}, &cli.Event{ID: event, OccurredAt: result.Usage.RecordedAt})
		}
		return writeSessionReceipt(cmd, fmt.Sprintf("Recorded %d tokens for", result.Usage.Counts.Total), result.Usage.TaskID, " ("+result.Usage.Role+")")
	}}
	record.Flags().StringVar(&o.HoldID, "hold", "", "Use this build or review session ID")
	record.Flags().StringVar(&o.Actor, "actor", "", "Identify the session's actor")
	record.Flags().StringVar(&o.Format, "tool", "", "Select the agent tool parser: codex or claude")
	record.Flags().StringVar(&o.Input, "tool-output", "", "Read the agent's stdout from this file")
	record.Flags().StringVar(&o.ToolVersion, "tool-version", "", "Supply the tool version when the output has none")
	record.Flags().StringVar(&o.IdempotencyKey, "idempotency-key", "", "Use this retry key")
	cmd.AddCommand(record)
	cmd.AddCommand(newUsageReportCommand())
	return cmd
}
