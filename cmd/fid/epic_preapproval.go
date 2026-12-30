package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/persondecision"
	"github.com/mbell-nzl/fid/internal/policy"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	for _, leaf := range []string{"epic pre-approve", "epic withdraw"} {
		rootFlagCapabilities[leaf] = rootFlagCapability{Project: true, JSON: true}
	}
}

func newEpicPreApproveCommand(terminal func(any) bool, runner github.Runner) *cobra.Command {
	const op = "epic.pre-approve"
	var o epicwork.PreApprovalOptions
	cmd := &cobra.Command{Use: "pre-approve <epic>", Short: "Pre-approve an epic's work on its own branch (rehearsal only)", Args: canonicalExactArgs(op, 1), RunE: func(cmd *cobra.Command, args []string) error {
		if err := prepareRunCommand(cmd, args[0], op, &o.Options); err != nil {
			return err
		}
		if err := epicrun.RequireEnabled(); err != nil {
			return epicFailure(cmd, op, o.Actor, err)
		}
		if !terminal(cmd.InOrStdin()) || !terminal(cmd.ErrOrStderr()) {
			return epicFailure(cmd, op, o.Actor, fmt.Errorf("standard input and standard error must be terminals"))
		}
		o.Runner = runner
		cancelled := false
		reader := bufio.NewReader(cmd.InOrStdin())
		o.ConfirmRun = func(p epicwork.PreApprovalPreview) (bool, error) {
			if err := writeEpicPreviewWithRun(cmd, p.Plan, &p); err != nil {
				return false, err
			}
			line, err := reader.ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return false, fmt.Errorf("read epic pre-approval confirmation: %w", err)
			}
			yes := err == nil && strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r") == p.Plan.EpicID
			cancelled = !yes
			return yes, nil
		}
		o.ConfirmChanges = func(p epicwork.PreApprovalPreview) ([]epicwork.TaskAnswer, bool, error) {
			answers, yes, err := confirmChangedRun(cmd, reader, p)
			cancelled = err == nil && !yes
			return answers, yes, err
		}
		r, err := epicwork.PreApprove(cmd.Context(), o)
		if cancelled {
			return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.ErrOrStderr()).write(func(w io.Writer, renderer display.Renderer, width int) error {
				_, err := fmt.Fprintln(w, strings.Join(renderer.Muted("Epic pre-approval cancelled; nothing recorded", width), "\n"))
				return err
			})
		}
		if err != nil {
			return epicFailure(cmd, op, o.Actor, err)
		}
		return writeRunResult(cmd, op, r)
	}}
	cmd.Flags().StringVar(&o.Actor, "actor", "", "Person pre-approving the epic")
	cmd.Flags().StringVar(&o.Reason, "reason", "", "Why you pre-approve this plan")
	return cmd
}

func newEpicWithdrawCommand() *cobra.Command {
	const op = "epic.withdraw"
	var o epicwork.Options
	cmd := &cobra.Command{Use: "withdraw <epic>", Short: "Withdraw an epic's pre-approval", Args: canonicalExactArgs(op, 1), RunE: func(cmd *cobra.Command, args []string) error {
		if err := prepareRunCommand(cmd, args[0], op, &o); err != nil {
			return err
		}
		r, err := epicwork.Withdraw(o)
		if err != nil {
			return epicFailure(cmd, op, o.Actor, err)
		}
		return writeRunResult(cmd, op, r)
	}}
	cmd.Flags().StringVar(&o.Actor, "actor", "", "Person withdrawing the pre-approval")
	cmd.Flags().StringVar(&o.Reason, "reason", "", "Why you withdraw the pre-approval")
	return cmd
}

func prepareRunCommand(cmd *cobra.Command, epic, op string, o *epicwork.Options) error {
	for _, flag := range []string{"actor", "reason"} {
		if err := requireCanonicalFlag(cmd, op, flag); err != nil {
			return err
		}
	}
	root, err := rebuildWorkspaceRoot(cmd)
	if err != nil {
		return renderHoldFailure(cmd, op, err)
	}
	if !policy.Allows(o.Actor, policy.PersonDecisions) {
		return epicFailure(cmd, op, o.Actor, &persondecision.DeniedError{Actor: o.Actor})
	}
	o.WorkspaceRoot, o.MigrationsFS, o.EpicID, o.Clock = root, fidmigrations.FS, epic, commandDisplayEnvironment(cmd).now
	return nil
}

func writeRunResult(cmd *cobra.Command, op string, r epicwork.RunResult) error {
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	at, verb, details := r.Run.At, "Pre-approved epic", r.Run.Branch
	fields := map[string]any{"run": r.Run}
	if r.Reapproval != nil {
		at, verb, details = r.Reapproval.At, "Re-approved epic", r.Reapproval.ID+" · "+r.Run.Branch
		fields["reapproval"] = r.Reapproval
	}
	if r.Withdrawal != nil {
		at, verb, details = r.Withdrawal.At, "Withdrew pre-approval", "No epic merge attempt has been sent"
		fields["withdrawal"] = r.Withdrawal
		fields["merge_attempts"] = r.MergeAttempts
		if len(r.MergeAttempts) > 0 {
			details = fmt.Sprintf("%d epic merge attempt(s) recorded", len(r.MergeAttempts))
			for _, receipt := range r.MergeAttempts {
				details += " · " + receipt.Attempt.ID + ": " + receipt.Summary()
			}
		}
	}
	if jsonMode {
		return cli.WriteSuccess(cmd.OutOrStdout(), op, fields, &cli.Event{ID: r.EventID, OccurredAt: at})
	}
	return writePersonReceipt(cmd, verb, r.Run.EpicID, r.Run.ID+" · "+details, []string{r.Run.ID})
}
