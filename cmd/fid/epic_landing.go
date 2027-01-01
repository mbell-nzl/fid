package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["merge epic-landing"] = rootFlagCapability{Project: true, JSON: true}
}

func newEpicLandingCommand(runner github.Runner) *cobra.Command {
	const op = "merge.epic-landing"
	var actor, pr, head, base string
	cmd := &cobra.Command{Use: "epic-landing <epic> <run>", Short: "Collect exact-head checks and CI for an epic landing draft", Args: canonicalExactArgs(op, 2), RunE: func(cmd *cobra.Command, args []string) error {
		o, err := epicLoopMergeOptions(cmd, op, actor, "")
		if err != nil {
			return err
		}
		options := epicwork.Options{WorkspaceRoot: o.WorkspaceRoot, MigrationsFS: o.MigrationsFS, EpicID: args[0], Actor: actor, Clock: o.Clock}
		if pr == "" && (head != "" || base != "") || pr != "" && (head == "" || base == "") {
			return reviewFailure(cmd, op, fmt.Errorf("collecting landing evidence requires --pr, --head and --base together"), "")
		}
		ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if pr == "" {
			plan, err := epicwork.LandingPlan(options, args[1])
			if err != nil {
				return reviewFailure(cmd, op, err, "")
			}
			return writeAutomaticReceipt(cmd, op, plan, "Epic landing: "+plan.State)
		}
		plan, err := epicwork.CollectLanding(ctx, options, args[1], head, base, pr, runner)
		if err != nil {
			return reviewFailure(cmd, op, err, "")
		}
		return writeAutomaticReceipt(cmd, op, plan, "Epic landing: "+plan.State)
	}}
	cmd.Flags().StringVar(&actor, "actor", "", "Work actor collecting the evidence")
	cmd.Flags().StringVar(&pr, "pr", "", "Exact open landing draft")
	cmd.Flags().StringVar(&head, "head", "", "Exact epic branch head")
	cmd.Flags().StringVar(&base, "base", "", "Exact default branch tip")
	return cmd
}
