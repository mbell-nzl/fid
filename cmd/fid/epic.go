package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/lockguard"

	"github.com/mattn/go-isatty"
	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/persondecision"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/project"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	for _, leaf := range []string{"epic approve", "epic validation add", "epic validation update", "epic validation remove"} {
		rootFlagCapabilities[leaf] = rootFlagCapability{Project: true, JSON: true}
	}
}

func newEpicCommandWithTerminal(terminal func(any) bool) *cobra.Command {
	if terminal == nil {
		terminal = func(stream any) bool {
			return initIsTerminal(stream, func(fd uintptr) bool { return isatty.IsTerminal(fd) })
		}
	}
	cmd := &cobra.Command{Use: "epic", Short: "Approve epic plans and record validation evidence"}
	validation := &cobra.Command{Use: "validation", Short: "Maintain an epic's validation list"}
	for _, action := range []string{"add", "update", "remove"} {
		validation.AddCommand(newEpicValidationChange(action))
	}
	validation.AddCommand(newEpicEvidenceCommand("pass"), newEpicEvidenceCommand("verify"))
	cmd.AddCommand(validation, newEpicApproveCommand(terminal))
	return cmd
}

func newEpicValidationChange(action string) *cobra.Command {
	var o epicwork.Options
	op := "epic.validation." + action
	use, n := action+" <epic>", 1
	if action != "add" {
		use += " <id>"
		n = 2
	}
	short := map[string]string{"add": "Add an epic validation", "update": "Update an epic validation", "remove": "Remove an epic validation"}[action]
	cmd := &cobra.Command{Use: use, Short: short, Args: canonicalExactArgs(op, n), RunE: func(cmd *cobra.Command, args []string) error {
		required := []string{"actor", "idempotency-key"}
		if action != "remove" {
			required = append(required, "claim", "verifier")
		}
		for _, flag := range required {
			if err := requireCanonicalFlag(cmd, op, flag); err != nil {
				return err
			}
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return renderHoldFailure(cmd, op, err)
		}
		o.WorkspaceRoot, o.MigrationsFS, o.EpicID, o.Clock = root, fidmigrations.FS, args[0], commandDisplayEnvironment(cmd).now
		if len(args) > 1 {
			o.ValidationID = args[1]
		}
		o.RecipeSet = cmd.Flags().Changed("recipe")
		r, err := epicwork.Change(o, action)
		if err != nil {
			return epicFailure(cmd, op, o.Actor, err)
		}
		return writeEpicResult(cmd, op, r, root)
	}}
	cmd.Flags().StringVar(&o.Actor, "actor", "", "Who changes the validation")
	cmd.Flags().StringVar(&o.IdempotencyKey, "idempotency-key", "", "Retry key")
	if action != "remove" {
		cmd.Flags().StringVar(&o.Validation.Claim, "claim", "", "Claim to validate")
		cmd.Flags().StringVar(&o.Validation.Verifier, "verifier", "", "check:<name>, review:<profile> or human")
		cmd.Flags().StringVar(&o.Validation.Recipe, "recipe", "", "Project-relative fixture recipe")
	}
	return cmd
}

func newEpicApproveCommand(terminal func(any) bool) *cobra.Command {
	var o epicwork.Options
	const op = "epic.approve"
	cmd := &cobra.Command{Use: "approve <epic>", Short: "Approve the previewed epic plan as a person", Args: canonicalExactArgs(op, 1), RunE: func(cmd *cobra.Command, args []string) error {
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
		if !terminal(cmd.InOrStdin()) || !terminal(cmd.ErrOrStderr()) {
			return epicFailure(cmd, op, o.Actor, fmt.Errorf("standard input and standard error must be terminals"))
		}
		o.WorkspaceRoot, o.MigrationsFS, o.EpicID, o.Clock = root, fidmigrations.FS, args[0], commandDisplayEnvironment(cmd).now
		cancelled := false
		o.Confirm = func(p epicplan.Plan) (bool, error) {
			if err := writeEpicPreview(cmd, p); err != nil {
				return false, err
			}
			line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return false, fmt.Errorf("read epic approval confirmation: %w", err)
			}
			yes := err == nil && strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r") == p.EpicID
			cancelled = !yes
			return yes, nil
		}
		r, err := epicwork.Approve(o)
		if cancelled {
			return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.ErrOrStderr()).write(func(w io.Writer, r display.Renderer, width int) error {
				_, err := fmt.Fprintln(w, "\n"+strings.Join(r.Muted("Epic approval cancelled; nothing recorded", width), "\n"))
				return err
			})
		}
		if err != nil {
			return epicFailure(cmd, op, o.Actor, err)
		}
		return writeEpicResult(cmd, op, r, root)
	}}
	cmd.Flags().StringVar(&o.Actor, "actor", "", "Person approving the epic")
	cmd.Flags().StringVar(&o.Reason, "reason", "", "Why you approve the plan")
	cmd.Flags().StringVar(&o.IdempotencyKey, "idempotency-key", "", "Retry key")
	return cmd
}

func writeEpicPreview(cmd *cobra.Command, p epicplan.Plan) error {
	if err := lockguard.Check("blocking terminal prompt"); err != nil {
		return err
	}
	return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.ErrOrStderr()).write(func(w io.Writer, r display.Renderer, width int) error {
		role := func(role display.Role, text string) string { return r.Colorize(role, cli.EscapeControlText(text)) }
		lines := []string{display.TopBorder(role(display.RoleHeader, "fid epic approve"), "", width), "", "  Approve epic " + role(display.RoleID, p.EpicID), "", "  " + role(display.RoleHeader, "PLAN")}
		row := func(text string, keep ...string) {
			for _, part := range display.Wrap(text, width-4, width-4, keep...) {
				lines = append(lines, "  "+part)
			}
		}
		if len(p.Tasks) == 0 {
			lines = append(lines, "  "+strings.Join(r.Muted("No tasks", width-4), "\n  "))
		}
		for _, t := range p.Tasks {
			state := display.StateText(t.State)
			if t.Kind == "task" {
				lane := "not set"
				if t.Lane != "" {
					lane = laneLabel(t.Lane)
				}
				state += " · " + lane
			}
			if t.Accept {
				state += " · will accept"
			}
			textRole := display.RoleNormal
			if t.State == "cancelled" {
				textRole = display.RoleMuted
			}
			row(role(display.RoleID, t.ID)+" "+role(textRole, t.Title)+" · "+role(textRole, state), cli.EscapeControlText(t.ID))
		}
		lines = append(lines, "", "  "+role(display.RoleHeader, "VALIDATIONS:"))
		if len(p.Validations) == 0 {
			lines = append(lines, "  "+strings.Join(r.Muted("No validations", width-4), "\n  "))
		}
		for _, v := range p.Validations {
			row(role(display.RoleID, v.ID)+" "+role(display.RoleNormal, v.Claim)+" · "+role(display.RoleNormal, v.Verifier)+" · "+role(display.RoleNormal, v.Recipe), cli.EscapeControlText(v.ID), cli.EscapeControlText(v.Recipe))
		}
		lines = append(lines, display.BottomBorder(width))
		_, err := fmt.Fprintf(w, "%s\nType %s to approve: ", strings.Join(lines, "\n"), cli.EscapeControlText(p.EpicID))
		return err
	})
}

func epicFailure(cmd *cobra.Command, op, actor string, cause error) error {
	var source *policy.SourceError
	if errors.As(cause, &source) {
		return renderHoldFailure(cmd, op, cause)
	}
	if !policy.Allows(actor, policy.WorkSet) || (op == "epic.approve" || op == "epic.validation.pass") && !policy.Allows(actor, policy.PersonDecisions) {
		return renderHoldFailure(cmd, op, &persondecision.DeniedError{Actor: actor})
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	// Keep canonical failures unchanged. Only the human generic-input advice
	// differs from reviewFailure's fallback; shared refusals keep their evidence.
	if jsonMode || errors.Is(cause, project.ErrNotFound) {
		return reviewFailure(cmd, op, cause, "")
	}
	if refused := renderRepositoryRefusal(cmd, cause); refused != nil {
		return refused
	}
	for _, classify := range []func(error) (cli.Failure, bool, error){lockUnavailableFailure, journalReplayFailure} {
		_, handled, err := classify(cause)
		if err != nil {
			return err
		}
		if handled {
			return reviewFailure(cmd, op, cause, "")
		}
	}
	var conflict *journal.IdempotencyConflictError
	var input *cli.InputError
	if errors.As(cause, &conflict) || errors.As(cause, &input) {
		return reviewFailure(cmd, op, cause, "")
	}
	allowed := "an open epic and a valid validation claim, verifier and recipe"
	switch op {
	case "epic.approve":
		allowed = "an open epic plan approved by a person on input and error terminals"
	case "epic.validation.remove":
		allowed = "an open epic and an existing validation ID"
	case "epic.validation.pass":
		allowed = "an open epic and a review or human validation passed by a person on the default-branch commit"
	case "epic.validation.verify":
		allowed = "an open epic with no open tasks and check validations from the default-branch policy"
	}
	return writeFailure(cmd, false, op, cause, cli.CodeInvalidArgument, cli.BoundedMessage(cause.Error()), nil, map[string]any{"argument": "epic", "value": nil, "allowed": []string{allowed}})
}

func writeEpicResult(cmd *cobra.Command, op string, r epicwork.Result, root string) error {
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteSuccess(cmd.OutOrStdout(), op, map[string]any{"epic_id": r.EpicID, "validation": r.Validation, "decision_id": r.DecisionID, "accepted": r.Accepted, "checks": r.Checks, "warnings": r.Warnings, "occurred_at": r.At}, &cli.Event{ID: r.EventID, OccurredAt: r.At})
	}
	switch op {
	case "epic.approve":
		err = writePersonReceipt(cmd, "Approved epic", r.EpicID, "", nil)
	case "epic.validation.pass", "epic.validation.verify":
		err = writeEpicEvidenceResult(cmd, op, r, root)
	default:
		verb := map[string]string{"epic.validation.add": "Added validation", "epic.validation.update": "Updated validation", "epic.validation.remove": "Removed validation"}[op]
		err = writePersonReceipt(cmd, verb, r.EpicID, r.Validation.ID+" · "+r.Validation.Claim, []string{r.Validation.ID})
	}
	if err != nil {
		return err
	}
	return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout()).write(func(w io.Writer, renderer display.Renderer, width int) error {
		for _, warning := range r.Warnings {
			if _, err := fmt.Fprintln(w, strings.Join(renderer.Warning(warning, width), "\n")); err != nil {
				return err
			}
		}
		return nil
	})
}
