package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	for _, leaf := range []string{"review record", "review list"} {
		rootFlagCapabilities[leaf] = rootFlagCapability{Project: true, JSON: true}
	}
}

func newReviewCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "review", Short: "Record and read attributed reviews"}
	cmd.AddCommand(newReviewRecordCommand(), newReviewListCommand(), newReviewPostCommand())
	return cmd
}

func newReviewRecordCommand() *cobra.Command {
	var input, actor, key, handoff string
	cmd := &cobra.Command{Use: "record <task>", Short: "Record a review session and its findings", Args: canonicalExactArgs("review.record", 1), RunE: func(cmd *cobra.Command, args []string) error {
		for _, flag := range []string{"input", "actor", "idempotency-key"} {
			if err := requireCanonicalFlag(cmd, "review.record", flag); err != nil {
				return err
			}
		}
		if !policy.Allows(actor, policy.WorkSet) {
			return reviewFailure(cmd, "review.record", fmt.Errorf("service actors cannot record reviews"), actor)
		}
		var in reviewrecord.Input
		if err := readDescriptorInput(cmd.InOrStdin(), input, inputDescriptorRegistry["review record"], &in); err != nil {
			return reviewFailure(cmd, "review.record", err, "")
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return reviewFailure(cmd, "review.record", err, "")
		}
		result, err := reviewwork.Record(reviewwork.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, TaskID: args[0], Actor: actor, IdempotencyKey: key, ExpectedHandoff: handoff, Input: in, Clock: commandDisplayEnvironment(cmd).now})
		if err != nil {
			return reviewFailure(cmd, "review.record", err, "")
		}
		postRecordedRound(cmd, root, result.Round.ID)
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		var round any = result.Round
		if result.Round.Stream == "judge" {
			conn, err := reviewwork.OpenProjection(root)
			if err != nil {
				return err
			}
			visible, err := reviewrecord.VisibleRound(conn, result.Round)
			_ = conn.Close()
			if err != nil {
				return err
			}
			round = visible
			if !jsonMode {
				return writePersonReceipt(cmd, "Recorded review", result.Round.ID, visible.JudgeText(), nil)
			}
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "review.record", map[string]any{"round": round}, &cli.Event{ID: result.EventID, OccurredAt: result.At})
		}
		return writePersonReceipt(cmd, "Recorded review", result.Round.ID, result.Round.Stream+" · "+result.Round.Verdict, nil)
	}}
	cmd.Flags().StringVar(&input, "input", "", "Read review JSON input")
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the review record to this actor")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Use this retry key")
	cmd.Flags().StringVar(&handoff, "handoff", "", "Require this exact current hand-off")
	installInputDescriptor(cmd, inputDescriptorRegistry["review record"])
	return cmd
}

func newReviewListCommand() *cobra.Command {
	return &cobra.Command{Use: "list <task>", Short: "Read recorded reviews and their findings", RunE: func(cmd *cobra.Command, args []string) error {
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return reviewFailure(cmd, "review.list", err, "")
		}
		if _, err := journal.EnsureProjectionFresh(root, fidmigrations.FS); err != nil {
			return reviewFailure(cmd, "review.list", err, "")
		}
		views, err := reviewwork.List(root, args[0])
		if err != nil {
			return reviewFailure(cmd, "review.list", err, "")
		}
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "review.list", map[string]any{"task_id": args[0], "rounds": views}, nil)
		}
		environment := commandDisplayEnvironment(cmd)
		return writeHuman(cmd, environment, func(w io.Writer, renderer display.Renderer, width int) error {
			return reviewwork.WriteText(w, args[0], views, renderer, environment.now(), width)
		})
	}}
}

func reviewFailure(cmd *cobra.Command, operation string, cause error, actor string) error {
	if refused := renderRepositoryRefusal(cmd, cause); refused != nil {
		return refused
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	var common *cli.Failure
	if errors.Is(cause, project.ErrNotFound) {
		failure, err := issueMutationFailure(cmd, operation, "", cause)
		if err != nil {
			return err
		}
		common = &failure
	}
	for _, classify := range []func(error) (cli.Failure, bool, error){lockUnavailableFailure, journalReplayFailure} {
		failure, handled, err := classify(cause)
		if err != nil {
			return err
		}
		if handled {
			common = &failure
			break
		}
	}
	if common != nil {
		if jsonMode {
			return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), operation, *common, cause)
		}
		return writeHumanFailure(cmd, operation, *common, cause)
	}
	if actor != "" {
		return writeFailure(cmd, jsonMode, operation, cause, cli.CodeAuthorityDenied, cause.Error(), nil, map[string]any{"actor_id": actor, "operation": operation, "required_actions": []string{"review"}, "required_capabilities": []string{"review"}})
	}
	var conflict *journal.IdempotencyConflictError
	if errors.As(cause, &conflict) {
		return writeFailure(cmd, jsonMode, operation, cause, cli.CodeIdempotencyConflict, "idempotency key is bound to another request", nil, idempotencyConflictDetails(conflict))
	}
	var input *cli.InputError
	if errors.As(cause, &input) {
		return writeFailure(cmd, jsonMode, operation, cause, cli.CodeInvalidArgument, input.Error(), nil, input.Details())
	}
	argument, allowed := "input", "an independent review of the latest hand-off"
	switch operation {
	case "epic.pre-approve":
		argument, allowed = "epic", "a sequential epic with a before-landing validation, green default-branch CI, protected paths and a person on input and error terminals"
	case "epic.withdraw":
		argument, allowed = "epic", "an open epic run and a person withdrawing its approval"
	case "merge.epic-record":
		argument, allowed = "task", "a permitted epic task merge at the exact hand-off and run target"
	case "merge.epic-observe":
		argument, allowed = "attempt", "a recorded epic task merge with a verified GitHub outcome"
	case "merge.epic-update":
		argument, allowed = "run", "a current idle epic run with a green main update"
	case "merge.epic-landing":
		argument, allowed = "run", "a current finished epic run and its exact open landing draft"
	case "merge.epic-verify":
		argument, allowed = "run", "a current pre-approved run with accounted, fetched branches"
	case "merge.record":
		argument, allowed = "task", "an agent recording a ready hand-off at its exact head"
	case "merge.finish":
		argument, allowed = "intent", "the attempt actor recording a merge outcome"
	case "merge.clear":
		argument, allowed = "request", "a person clearing an active automatic merge stop with a reason"
	case "task.hold":
		argument, allowed = "task", "a person holding a task in review with a reason"
	case "task.approve":
		argument, allowed = "task", "an interactive person approving a task in review with local hand-off objects"
	case "task.waive":
		argument, allowed = "task", "an interactive person lowering gates for a handed-off task in review"
	case "finding.answer", "finding.defer":
		argument, allowed = "finding", "an open finding and a builder or person"
	case "review.post":
		argument, allowed = "round", "a recorded review round"
	}
	return writeFailure(cmd, jsonMode, operation, cause, cli.CodeInvalidArgument, cli.BoundedMessage(cause.Error()), nil, map[string]any{"argument": argument, "value": nil, "allowed": []string{allowed}})
}
