package main

import (
	"errors"
	"io"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/mbell-nzl/fid/internal/status"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["status"] = rootFlagCapability{Project: true, JSON: true}
}

func newStatusCommand() *cobra.Command {
	var all bool
	var since string
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show what needs you, recent merges, work in progress and ready.",
		Long: "Show what needs you, merges in the last 24 hours, the epics and tasks in progress and ready, and how current the ledger's backup is.\n\n" +
			"--since changes the merge window: a local date (YYYY-MM-DD) or whole hours or days ago (36h, 7d).\n" +
			"READY excludes tasks in blocked epics and shows at most 10 tasks; --all shows every remaining task. --json is always uncapped.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := rebuildWorkspaceRoot(cmd)
			if err != nil {
				return renderStatusFailure(cmd, err)
			}
			environment := commandDisplayEnvironment(cmd)
			var window *string
			if cmd.Flags().Changed("since") {
				window = &since
			}
			result, err := status.Build(status.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS,
				Environment: environment.environ, Now: environment.now(), Since: window})
			if err != nil {
				return renderStatusFailure(cmd, err)
			}
			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "project.status", result.Fields(), nil)
			}
			return writeHuman(cmd, environment, func(w io.Writer, renderer display.Renderer, width int) error {
				return status.WriteText(w, result, renderer, all, width)
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Show every task to do")
	cmd.Flags().StringVar(&since, "since", "", "Show merges since a local date (YYYY-MM-DD) or whole hours or days ago (36h, 7d)")
	return cmd
}

func renderStatusFailure(cmd *cobra.Command, cause error) error {
	if refused := renderRepositoryRefusal(cmd, cause); refused != nil {
		return refused
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	failure, err := statusFailure(cmd, cause)
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), "project.status", failure, cause)
	}
	return writeHumanFailure(cmd, "project.status", failure, cause)
}

func statusFailure(cmd *cobra.Command, cause error) (cli.Failure, error) {
	var invalid *status.InvalidSince
	if errors.As(cause, &invalid) {
		return cli.NewFailure(cli.CodeInvalidArgument, cli.BoundedMessage(invalid.Error()), nil,
			map[string]any{"argument": "--since", "value": invalid.Value, "allowed": []string{"YYYY-MM-DD", "whole hours or days, such as 36h or 7d"}})
	}
	if errors.Is(cause, project.ErrNotFound) {
		return issueMutationFailure(cmd, "project.status", "", cause)
	}
	if failure, handled, err := journalReplayFailure(cause); err != nil || handled {
		return failure, err
	}
	return cli.NewFailure(cli.CodeInternalError, cli.BoundedMessage("status failed: "+cause.Error()), nil, map[string]any{})
}
