package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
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
	cmd := &cobra.Command{Use: "epic", Short: "Inspect epics, approve plans and record validation evidence"}
	validation := &cobra.Command{Use: "validation", Short: "Maintain an epic's validation list"}
	for _, action := range []string{"add", "update", "remove"} {
		validation.AddCommand(newEpicValidationChange(action))
	}
	validation.AddCommand(newEpicEvidenceCommand("pass", terminal), newEpicEvidenceCommand("verify", terminal))
	cmd.AddCommand(validation, newEpicApproveCommand(terminal), newEpicReportCommand(), newEpicPreApproveCommand(terminal, nil), newEpicWithdrawCommand())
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
		o.AfterLandingSet = cmd.Flags().Changed("after-landing")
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
		cmd.Flags().StringVar(&o.Validation.AfterLanding, "after-landing", "", "Reason the validation must wait until landing (omit for before landing)")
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
	return writeEpicPreviewWithRun(cmd, p, nil)
}

func writeEpicPreviewWithRun(cmd *cobra.Command, p epicplan.Plan, run *epicwork.PreApprovalPreview) error {
	if err := lockguard.Check("blocking terminal prompt"); err != nil {
		return err
	}
	return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.ErrOrStderr()).write(func(w io.Writer, r display.Renderer, width int) error {
		role := func(role display.Role, text string) string { return r.Colorize(role, cli.EscapeControlText(text)) }
		command, heading := "fid epic approve", "Approve epic "
		if run != nil {
			command, heading = "fid epic pre-approve", "Pre-approve epic "
		}
		lines := []string{display.TopBorder(role(display.RoleHeader, command), "", width), "", "  " + heading + role(display.RoleID, p.EpicID), "", "  " + role(display.RoleHeader, "PLAN")}
		row := func(text string, keep ...string) {
			for _, part := range display.Wrap(text, width-4, width-4, keep...) {
				lines = append(lines, "  "+part)
			}
		}
		if len(p.Tasks) == 0 {
			lines = append(lines, "  "+strings.Join(r.Muted("No tasks", width-4), "\n  "))
		}
		if snapshot := p.Binding.Snapshot; snapshot != nil {
			row("Scheduling: " + role(display.RoleNormal, snapshot.Scheduling))
			if len(snapshot.BlockedBy) != 0 {
				row("Epic blocked by "+role(display.RoleID, strings.Join(snapshot.BlockedBy, ", ")), snapshot.BlockedBy...)
			}
		}
		taskRows, err := epicPreviewRows(r, width-2, p.Tasks, p.Binding.Snapshot)
		if err != nil {
			return err
		}
		lines = append(lines, taskRows...)
		if len(p.Changes) != 0 {
			lines = append(lines, "", "  "+role(display.RoleHeader, "CHANGES SINCE APPROVAL:"))
			for _, change := range p.Changes {
				row(role(display.RoleNormal, change))
			}
		}
		lines = append(lines, "", "  "+role(display.RoleHeader, "VALIDATIONS:"))
		if len(p.Validations) == 0 {
			lines = append(lines, "  "+strings.Join(r.Muted("No validations", width-4), "\n  "))
		}
		for _, v := range p.Validations {
			parts := []string{role(display.RoleID, v.ID) + " " + role(display.RoleNormal, v.Claim), role(display.RoleNormal, v.Verifier)}
			if v.Recipe != "" {
				parts = append(parts, role(display.RoleNormal, v.Recipe))
			}
			parts = append(parts, role(display.RoleNormal, v.Timing()))
			row(strings.Join(parts, " · "), cli.EscapeControlText(v.ID), cli.EscapeControlText(v.Recipe))
		}
		if snapshot := p.Binding.Snapshot; snapshot != nil && snapshot.Documents != nil && len(snapshot.Documents.Files) != 0 {
			lines = append(lines, "", "  "+role(display.RoleHeader, "DOCUMENTS:"))
			row("Default branch " + role(display.RoleNormal, snapshot.Documents.Commit))
			for _, document := range snapshot.Documents.Files {
				digest := document.Digest
				if document.Missing {
					digest = "missing"
				}
				row(role(display.RoleID, document.Subject)+" "+role(display.RoleNormal, document.Path)+" · "+role(display.RoleNormal, digest), cli.EscapeControlText(document.Path))
			}
		}
		prompt := "Type %s to approve: "
		if run != nil {
			lines = append(lines, "", "  "+role(display.RoleHeader, "RUN"))
			row("Branch: " + role(display.RoleNormal, run.Branch))
			row("Starting commit: " + role(display.RoleNormal, run.Base.Ref+" "+run.Base.Commit))
			row("Starting commit push CI: green")
			row("Repository: " + role(display.RoleNormal, run.Repository))
			lines = append(lines, "", "  "+role(display.RoleHeader, "PROTECTED PATHS"))
			for _, pattern := range run.ProtectedPaths {
				row(role(display.RoleNormal, pattern), cli.EscapeControlText(pattern))
			}
			for _, path := range slices.Sorted(maps.Keys(run.Documents)) {
				lines = append(lines, "", "  "+role(display.RoleHeader, path))
				for _, line := range strings.Split(run.Documents[path], "\n") {
					row(role(display.RoleNormal, line))
				}
			}
			lines = append(lines, "")
			row("By confirming, you confirm that no task needs an earlier task installed first.")
			prompt = "Type %s to pre-approve and confirm: "
		}
		lines = append(lines, display.BottomBorder(width))
		_, err = fmt.Fprintf(w, "%s\n"+prompt, strings.Join(lines, "\n"), cli.EscapeControlText(p.EpicID))
		return err
	})
}

func epicPreviewRequirements(r display.Renderer, width int, task epicplan.TaskBinding) []string {
	var lines []string
	row := func(text string, keep ...string) {
		for _, part := range display.Wrap(cli.EscapeControlText(text), width-2, width-2, keep...) {
			lines = append(lines, "    "+r.Colorize(display.RoleNormal, part))
		}
	}
	if task.Kind == "subtask" {
		row("Parent "+task.ParentID, task.ParentID)
	}
	if task.Sequence != nil {
		row(fmt.Sprintf("Sequence %d", *task.Sequence))
	}
	if task.Priority != nil {
		row(fmt.Sprintf("Priority %d", *task.Priority))
	}
	if len(task.BlockedBy) != 0 {
		row("Blocked by "+strings.Join(task.BlockedBy, ", "), task.BlockedBy...)
	}
	if len(task.Blocks) != 0 {
		row("Blocks "+strings.Join(task.Blocks, ", "), task.Blocks...)
	}
	for _, c := range task.Criteria {
		row(fmt.Sprintf("%s · %s", c.ID, c.Text), c.ID)
	}
	return lines
}

func epicPreviewRows(r display.Renderer, width int, tasks []epicplan.Task, snapshot *epicplan.Snapshot) ([]string, error) {
	idWidth := 0
	for _, task := range tasks {
		idWidth = max(idWidth, display.VisibleWidth(cli.EscapeControlText(task.ID)))
	}
	var lines []string
	for _, task := range tasks {
		var binding *epicplan.TaskBinding
		if snapshot != nil {
			binding = snapshot.Task(task.ID)
			if binding == nil {
				return nil, fmt.Errorf("preview has no plan for %s", task.ID)
			}
			task.Lane = binding.Lane
		}
		symbol, symbolRole := issueReadMark(task.Kind, task.State)
		row := display.ReferenceRow{
			Prefix: "  ", Symbol: symbol, SymbolRole: symbolRole,
			ID: task.ID, Title: task.Title, Right: display.StateText(task.State),
			IDWidth: idWidth, Width: width, RightRole: display.RoleMuted,
		}
		if task.Accept || task.RenewAcceptance {
			row.Note = "will accept"
		}
		if task.Kind == "task" {
			var lane *string
			if task.Lane != "" {
				lane = &task.Lane
			}
			lines = append(lines, r.TaskReferenceRow(row, lane)...)
		} else {
			lines = append(lines, r.ReferenceRow(row)...)
		}
		if binding != nil {
			lines = append(lines, epicPreviewRequirements(r, width-2, *binding)...)
		}
	}
	return lines, nil
}

func epicFailure(cmd *cobra.Command, op, actor string, cause error) error {
	var source *policy.SourceError
	if errors.As(cause, &source) {
		return renderHoldFailure(cmd, op, cause)
	}
	if !policy.Allows(actor, policy.WorkSet) || (op == "epic.approve" || op == "epic.validation.pass" || op == "epic.pre-approve" || op == "epic.withdraw") && !policy.Allows(actor, policy.PersonDecisions) {
		return renderHoldFailure(cmd, op, &persondecision.DeniedError{Actor: actor})
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	// Keep canonical failures unchanged. Only the human generic-input advice
	// differs from reviewFailure's fallback; shared refusals keep their evidence.
	if jsonMode || op == "epic.pre-approve" || op == "epic.withdraw" || errors.Is(cause, project.ErrNotFound) {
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
		allowed = "an open epic and a review or human validation on the default-branch commit, passed by a person with terminal input and error streams"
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
		result := map[string]any{"epic_id": r.EpicID, "validation": r.Validation, "decision_id": r.DecisionID, "accepted": r.Accepted, "checks": r.Checks, "warnings": r.Warnings, "occurred_at": r.At}
		if r.Landing != nil {
			result["landing"] = r.Landing
		}
		return cli.WriteSuccess(cmd.OutOrStdout(), op, result, &cli.Event{ID: r.EventID, OccurredAt: r.At})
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
