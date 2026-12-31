package main

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/holdwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() { rootFlagCapabilities["handoff"] = rootFlagCapability{Project: true, JSON: true} }

func newHandoffCommand(runner github.Runner) *cobra.Command {
	var hold, actor, pr, key, runID string
	cmd := &cobra.Command{Use: "handoff", Short: "Hand the held task to review with its recorded checks", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		for _, flag := range []string{"hold", "actor", "pr", "idempotency-key"} {
			if err := requireCanonicalFlag(cmd, "task.handoff", flag); err != nil {
				return err
			}
		}
		if !handoffrecord.ValidPR(pr) {
			return writeGrammarFailure(cmd, "task.handoff", cli.CodeInvalidArgument, "--pr must be a GitHub pull request URL", map[string]any{"argument": "--pr", "value": pr, "allowed": []string{"https://github.com/<owner>/<repo>/pull/<n>"}})
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return renderCheckOperationFailure(cmd, "task.handoff", err)
		}
		var expectedRunID *string
		if cmd.Flags().Changed("run-id") {
			expectedRunID = &runID
		}
		result, err := holdwork.Handoff(holdwork.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, HoldID: hold, Actor: actor, PR: pr, IdempotencyKey: key, ExpectedRunID: expectedRunID, Clock: commandDisplayEnvironment(cmd).now, Context: cmd.Context(), Runner: runner})
		if err != nil {
			return renderCheckOperationFailure(cmd, "task.handoff", err)
		}
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "task.handoff", result.Fields, &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt})
		}
		names := result.Fields["required_checks"].([]any)
		checks := "no checks required"
		if len(names) == 1 {
			checks = "1 check passed"
		} else if len(names) > 1 {
			checks = fmt.Sprintf("%d checks passed", len(names))
		}
		suffix := " to review · " + checks + " · PR #" + handoffrecord.PRNumber(result.Fields["pr"].(string))
		if target, ok := result.Fields["target"].(map[string]any); ok {
			suffix += " · target " + target["branch"].(string)
		}
		return writeSessionReceipt(cmd, "Handed", result.Fields["task_id"].(string), suffix)
	}}
	cmd.Flags().StringVar(&hold, "hold", "", "Use this session's hold ID")
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the action to this actor")
	cmd.Flags().StringVar(&pr, "pr", "", "Use this GitHub pull request URL")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Use this retry key")
	cmd.Flags().StringVar(&runID, "run-id", "", "Require the selected epic run ID (empty for ordinary work)")
	return cmd
}
