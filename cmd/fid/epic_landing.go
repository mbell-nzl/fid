package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["merge epic-landing"] = rootFlagCapability{Project: true, JSON: true}
}

func newEpicLandingCommand(runner github.Runner) *cobra.Command {
	const op = "merge.epic-landing"
	var actor, pr, head, base, reviewInput string
	var retryFailedChecks bool
	cmd := &cobra.Command{Use: "epic-landing <epic> <run>", Short: "Collect exact-head checks, CI and reviews for an epic landing draft", Args: canonicalExactArgs(op, 2), RunE: func(cmd *cobra.Command, args []string) error {
		o, err := epicLoopMergeOptions(cmd, op, actor, "")
		if err != nil {
			return err
		}
		options := epicwork.Options{WorkspaceRoot: o.WorkspaceRoot, MigrationsFS: o.MigrationsFS, EpicID: args[0], Actor: actor, Clock: o.Clock}
		if retryFailedChecks && pr == "" {
			return reviewFailure(cmd, op, fmt.Errorf("--retry-failed-checks requires draft collection"), "")
		}
		options.RetryFailedLandingChecks = retryFailedChecks
		if cmd.Flags().Changed("review-input") {
			if pr != "" || head != "" || base != "" {
				return reviewFailure(cmd, op, fmt.Errorf("--review-input cannot be combined with draft collection"), "")
			}
			in, err := readLandingReviewInput(reviewInput)
			if err != nil {
				return reviewFailure(cmd, op, err, "")
			}
			if _, err := epicwork.SubmitLandingReview(options, args[1], in); err != nil {
				return reviewFailure(cmd, op, err, "")
			}
		}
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
	cmd.Flags().BoolVar(&retryFailedChecks, "retry-failed-checks", false, "Explicitly retry failed checks for this landing binding")
	cmd.Flags().StringVar(&reviewInput, "review-input", "", "Record a whole-epic review or rollback JSON file")
	return cmd
}

func readLandingReviewInput(path string) (epicreview.Submission, error) {
	var in epicreview.Submission
	if err := config.CheckBuildAccess(os.Getenv, path, ""); err != nil {
		return in, err
	}
	file, err := os.Open(path)
	if err != nil {
		return in, fmt.Errorf("read landing review input: %w", err)
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(io.LimitReader(file, 1_048_577))
	if err != nil {
		return in, err
	}
	if len(raw) > 1_048_576 {
		return in, fmt.Errorf("landing review input exceeds 1 MiB")
	}
	if err := journal.DecodeStrictRecordJSON(string(raw), &in); err != nil {
		return in, fmt.Errorf("decode landing review input: %w", err)
	}
	return in, nil
}
