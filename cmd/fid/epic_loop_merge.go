package main

import (
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergework"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	for _, leaf := range []string{"merge epic-record", "merge epic-observe", "merge epic-verify", "merge epic-update"} {
		rootFlagCapabilities[leaf] = rootFlagCapability{Project: true, JSON: true}
	}
}

// These loop-facing adapters use the existing run gates and receipt writers.
// A record result authorizes one send. Observation never sends a request.
func newEpicMergeRecordCommand(runner github.Runner) *cobra.Command {
	const op = "merge.epic-record"
	var actor string
	var request mergework.EpicMergeRequest
	var early string
	cmd := &cobra.Command{Use: "epic-record <task>", Short: "Record one permitted task merge into its pre-approved epic", Args: canonicalExactArgs(op, 1), RunE: func(cmd *cobra.Command, args []string) error {
		o, err := epicLoopMergeOptions(cmd, op, actor, args[0], "handoff", "head", "base", "pr", "run-id", "branch")
		if err != nil {
			return err
		}
		if request.HandoffID == "" {
			attempt, err := mergework.RecordCleanEpicUpdate(cmd.Context(), o, request, early, runner)
			if err != nil {
				return epicMergeRecordFailure(cmd, op, o.TaskID, err)
			}
			return writeAutomaticReceipt(cmd, op, attempt, "Recorded clean epic update attempt "+attempt.ID)
		}
		if early != "" {
			return reviewFailure(cmd, op, fmt.Errorf("early update reason requires an empty hand-off"), "")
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
	cmd.Flags().StringVar(&request.HandoffID, "handoff", "", "Exact hand-off ID (empty for a clean update)")
	cmd.Flags().StringVar(&early, "early", "", "Reason to update main before the last task")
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
		history, err := mergework.VerifiedEpicRunBranches(cmd.Context(), o, args[0], args[1], runner)
		if err != nil {
			return reviewFailure(cmd, op, err, "")
		}
		needed, err := epicmerge.UpdateNeeded(o.WorkspaceRoot, history.Epic.Commit, history.Default.Commit)
		if err != nil {
			return reviewFailure(cmd, op, err, "")
		}
		return writeAutomaticReceipt(cmd, op, map[string]any{"epic_id": args[0], "run_id": args[1], "update_needed": needed}, fmt.Sprintf("Verified branches of %s (%s)", args[0], args[1]))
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

// The loop inspects the exact fetched tips between tasks. Only fid can
// create the durable repair when the update requires edits.
func newEpicUpdateCommand(runner github.Runner) *cobra.Command {
	const op = "merge.epic-update"
	var actor string
	var request mergework.UpdateRequest
	cmd := &cobra.Command{Use: "epic-update <epic> <run>", Short: "Inspect a main update or create its repair work item", Args: canonicalExactArgs(op, 2), RunE: func(cmd *cobra.Command, args []string) error {
		o, err := epicLoopMergeOptions(cmd, op, actor, "")
		if err != nil {
			return err
		}
		plan, err := mergework.PlanEpicUpdate(cmd.Context(), o, args[0], args[1], request, runner)
		if err != nil {
			return reviewFailure(cmd, op, err, "")
		}
		return writeAutomaticReceipt(cmd, op, plan, "Epic update: "+plan.State)
	}}
	cmd.Flags().StringVar(&actor, "actor", "", "Agent inspecting the update")
	cmd.Flags().StringVar(&request.Early, "early", "", "Reason to update before all tasks are in the epic")
	cmd.Flags().BoolVar(&request.Repair, "repair", false, "Create a repair when the clean tree needs edits")
	cmd.Flags().StringVar(&request.Base, "base", "", "Exact inspected epic tip requiring edits")
	cmd.Flags().StringVar(&request.Main, "main", "", "Exact inspected main tip requiring edits")
	return cmd
}
