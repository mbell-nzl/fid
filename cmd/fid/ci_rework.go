package main

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/holdwork"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["rework ci-failure"] = rootFlagCapability{Project: true, JSON: true}
}

func newCIFailureCommand() *cobra.Command {
	var actor string
	var failure mergerecord.CIFailure
	const operation = "rework.ci-failure"
	cmd := &cobra.Command{Use: "ci-failure <task>", Short: "Return a handed-off task for a failed required GitHub check", RunE: func(cmd *cobra.Command, args []string) error {
		for _, flag := range []string{"actor", "handoff", "head", "check", "run", "attempt", "url"} {
			if err := requireCanonicalFlag(cmd, operation, flag); err != nil {
				return err
			}
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return renderHoldFailure(cmd, operation, err)
		}
		result, err := holdwork.ReturnCIFailure(holdwork.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, TaskID: args[0], Actor: actor, Clock: commandDisplayEnvironment(cmd).now}, failure)
		if err != nil {
			return renderHoldFailure(cmd, operation, err)
		}
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		if jsonMode {
			var event *cli.Event
			if result.EventID != "" {
				event = &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt}
			}
			return cli.WriteSuccess(cmd.OutOrStdout(), operation, result.Fields, event)
		}
		if result.Fields["returned"] == true {
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Returned %s to its builder (%s): %s failed on %s (run %d, attempt %d)\n%s\n", args[0], result.Fields["id"], failure.Check, failure.Head, failure.RunID, failure.Attempt, cli.EscapeControlText(failure.URL))
		} else {
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "CI failure already recorded for %s (%s)\n", args[0], result.Fields["id"])
		}
		return err
	}}
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the observed CI failure")
	cmd.Flags().StringVar(&failure.HandoffID, "handoff", "", "Exact hand-off ID")
	cmd.Flags().StringVar(&failure.Head, "head", "", "Exact failed hand-off head")
	cmd.Flags().StringVar(&failure.Check, "check", "", "Required GitHub check that failed")
	cmd.Flags().Int64Var(&failure.RunID, "run", 0, "GitHub Actions run ID")
	cmd.Flags().Int64Var(&failure.Attempt, "attempt", 0, "GitHub Actions run attempt")
	cmd.Flags().StringVar(&failure.URL, "url", "", "GitHub Actions run or job link")
	return cmd
}
