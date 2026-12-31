package main

import (
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	for _, leaf := range []string{"merge epic-record", "merge epic-observe", "merge epic-verify"} {
		rootFlagCapabilities[leaf] = rootFlagCapability{Project: true, JSON: true}
	}
}

// These loop-facing adapters use the existing run gates and receipt writers.
// A record result authorizes one send. Observation never sends a request.
func newEpicMergeRecordCommand(runner github.Runner) *cobra.Command {
	const op = "merge.epic-record"
	var actor string
	var request mergework.EpicMergeRequest
	cmd := &cobra.Command{Use: "epic-record <task>", Short: "Record one permitted task merge into its pre-approved epic", Args: canonicalExactArgs(op, 1), RunE: func(cmd *cobra.Command, args []string) error {
		o, err := epicLoopMergeOptions(cmd, op, actor, args[0], "handoff", "head", "base", "pr", "run-id", "branch")
		if err != nil {
			return err
		}
		permit, err := mergework.PrepareEpicMerge(cmd.Context(), o, request, runner)
		if err != nil {
			return epicMergeRecordFailure(cmd, op, o.TaskID, err)
		}
		attempt, err := mergework.RecordEpicMergeAttempt(cmd.Context(), o, permit, runner)
		if err != nil {
			return epicMergeRecordFailure(cmd, op, o.TaskID, err)
		}
		return writeAutomaticReceipt(cmd, op, attempt, "Recorded epic merge attempt "+attempt.ID)
	}}
	cmd.Flags().StringVar(&actor, "actor", "", "Agent performing the merge")
	cmd.Flags().StringVar(&request.HandoffID, "handoff", "", "Exact hand-off ID")
	cmd.Flags().StringVar(&request.Head, "head", "", "Exact reviewed head")
	cmd.Flags().StringVar(&request.Base, "base", "", "Exact reviewed epic base")
	cmd.Flags().StringVar(&request.PR, "pr", "", "Hand-off pull request URL")
	cmd.Flags().StringVar(&request.Target.RunID, "run-id", "", "Recorded run ID")
	cmd.Flags().StringVar(&request.Target.Branch, "branch", "", "Recorded epic target branch")
	return cmd
}

func epicMergeRecordFailure(cmd *cobra.Command, op, task string, cause error) error {
	var waiting *github.EpicCIWaiting
	if !errors.As(cause, &waiting) {
		return reviewFailure(cmd, op, cause, "")
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	return writeFailure(cmd, jsonMode, op, cause, cli.Code("done-ci-waiting"), cli.BoundedMessage(cause.Error()),
		&cli.Subject{Type: cli.SubjectIssue, ID: task}, map[string]any{"gate": "ci", "reason": "ci-waiting", "record_ids": []string{}})
}

func newEpicMergeObserveCommand(runner github.Runner) *cobra.Command {
	const op = "merge.epic-observe"
	var actor string
	cmd := &cobra.Command{Use: "epic-observe <task> <attempt>", Short: "Reconcile an epic task merge against GitHub", Args: canonicalExactArgs(op, 2), RunE: func(cmd *cobra.Command, args []string) error {
		o, err := epicLoopMergeOptions(cmd, op, actor, args[0])
		if err != nil {
			return err
		}
		observed, err := mergework.ObserveEpicMerge(cmd.Context(), o, args[1], runner)
		if err != nil {
			return reviewFailure(cmd, op, err, "")
		}
		return writeAutomaticReceipt(cmd, op, observed, "Verified epic task merge "+observed.Commit.SHA)
	}}
	cmd.Flags().StringVar(&actor, "actor", "", "Agent observing the merge")
	return cmd
}

func newEpicMergeVerifyCommand(runner github.Runner) *cobra.Command {
	const op = "merge.epic-verify"
	var actor string
	cmd := &cobra.Command{Use: "epic-verify <epic> <run>", Short: "Verify the fetched branches of a pre-approved epic", Args: canonicalExactArgs(op, 2), RunE: func(cmd *cobra.Command, args []string) error {
		o, err := epicLoopMergeOptions(cmd, op, actor, "")
		if err != nil {
			return err
		}
		if err := mergework.VerifyEpicRunBranches(cmd.Context(), o, args[0], args[1], runner); err != nil {
			return reviewFailure(cmd, op, err, "")
		}
		return writeAutomaticReceipt(cmd, op, map[string]string{"epic_id": args[0], "run_id": args[1]}, fmt.Sprintf("Verified branches of %s (%s)", args[0], args[1]))
	}}
	cmd.Flags().StringVar(&actor, "actor", "", "Work actor verifying the run")
	return cmd
}

func epicLoopMergeOptions(cmd *cobra.Command, op, actor, task string, flags ...string) (mergework.Options, error) {
	for _, flag := range append([]string{"actor"}, flags...) {
		if err := requireCanonicalFlag(cmd, op, flag); err != nil {
			return mergework.Options{}, err
		}
	}
	root, err := rebuildWorkspaceRoot(cmd)
	if err != nil {
		return mergework.Options{}, reviewFailure(cmd, op, err, "")
	}
	return mergework.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, TaskID: task, Actor: actor, Clock: commandDisplayEnvironment(cmd).now}, nil
}
