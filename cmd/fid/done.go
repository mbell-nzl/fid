package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/donework"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/persondecision"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() { rootFlagCapabilities["done"] = rootFlagCapability{Project: true, JSON: true} }
func newDoneCommand(run github.Runner) *cobra.Command {
	var actor, key, reason string
	cmd := &cobra.Command{Use: "done [issue]", Short: "Complete a reviewed task, close an epic, or reconcile tasks in review", Args: doneArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireCanonicalFlag(cmd, "task.done", "actor"); err != nil {
			return err
		}
		if len(args) == 0 && cmd.Flags().Changed("idempotency-key") {
			return writeGrammarFailure(cmd, "task.done", cli.CodeInvalidArgument, "--idempotency-key requires a task", map[string]any{"argument": "--idempotency-key", "value": key, "allowed": []string{"supply a task"}})
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return renderCheckOperationFailure(cmd, "task.done", err)
		}
		if len(args) == 0 && cmd.Flags().Changed("reason") {
			return doneReasonUsage(cmd, reason)
		}
		if len(args) == 0 {
			return reconcileDone(cmd, donework.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, Actor: actor, Clock: commandDisplayEnvironment(cmd).now, Runner: run})
		}
		options := donework.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, TaskID: args[0], Actor: actor, IdempotencyKey: key, Reason: reason, Clock: commandDisplayEnvironment(cmd).now, Runner: run}
		epic, err := donework.EpicTarget(options)
		if err != nil {
			return renderCheckOperationFailure(cmd, "task.done", err)
		}
		if epic {
			return finishEpic(cmd, options)
		}
		if cmd.Flags().Changed("reason") {
			return doneReasonUsage(cmd, reason)
		}
		result, err := donework.Finish(cmd.Context(), options)
		postRevealedJudges(cmd, root, args[0])
		if err != nil {
			return renderDoneFailure(cmd, args[0], err)
		}
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "task.done", map[string]any{"status": "done", "completion": result.Completion}, &cli.Event{ID: result.EventID, OccurredAt: result.Completion.At})
		}
		return writePersonReceipt(cmd, "Completed", result.Completion.TaskID, "merged with CI green", nil)
	}}
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the action to this actor")
	cmd.Flags().StringVar(&reason, "reason", "", "Explain why the epic is closing")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Use this retry key")
	return cmd
}
func renderDoneFailure(cmd *cobra.Command, task string, cause error) error {
	var r *donework.Refusal
	if !errors.As(cause, &r) {
		return renderCheckOperationFailure(cmd, "task.done", cause)
	}
	var subject *cli.Subject
	if r.Code != "invalid-argument" {
		subject = &cli.Subject{Type: cli.SubjectIssue, ID: task}
	}
	f, err := cli.NewFailure(cli.Code(r.Code), cli.BoundedMessage(r.Message), subject, r.Details)
	if err != nil {
		return err
	}
	f.NextAction = r.Next
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), "task.done", f, cause)
	}
	return writeHumanFailure(cmd, "task.done", f, cause)
}

func doneArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 1 {
		return canonicalExactArgs("task.done", 1)(cmd, args)
	}
	return nil
}

func reconcileDone(cmd *cobra.Command, options donework.Options) error {
	outcomes, err := donework.Reconcile(cmd.Context(), options)
	for _, outcome := range outcomes {
		postRevealedJudges(cmd, options.WorkspaceRoot, outcome.TaskID)
	}
	if err != nil {
		return renderCheckOperationFailure(cmd, "task.done", err)
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteSuccess(cmd.OutOrStdout(), "task.done", map[string]any{"outcomes": outcomes}, nil)
	}
	return writeDoneOutcomes(cmd, outcomes)
}

func writeDoneOutcomes(cmd *cobra.Command, outcomes []donework.TaskOutcome) error {
	output := newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout())
	if len(outcomes) == 0 {
		return output.write(func(w io.Writer, r display.Renderer, width int) error {
			_, err := fmt.Fprintln(w, strings.Join(r.Muted("No tasks in review to reconcile", width), "\n"))
			return err
		})
	}
	for _, o := range outcomes {
		if o.Refusal == nil {
			if err := writePersonReceipt(cmd, "Completed", o.TaskID, "merged with CI green", nil); err != nil {
				return err
			}
			continue
		}
		if err := output.write(func(w io.Writer, r display.Renderer, width int) error {
			label := map[string]string{"waiting": "Waiting", "refused": "Refused", "github-unavailable": "GitHub unavailable"}[o.Status]
			symbol, role := display.SymbolWarning, display.RoleWarning
			if o.Status == "refused" {
				symbol, role = display.SymbolError, display.RoleError
			}
			message := o.Refusal.Message
			if gate, ok := o.Refusal.Details["gate"].(string); ok {
				message += " (" + gate + ")"
			}
			id := cli.EscapeControlText(o.TaskID)
			text := string(symbol) + " " + label + " " + id + " · " + cli.EscapeControlText(message)
			for index, line := range display.Wrap(text, width, width-2, id) {
				before, after, found := strings.Cut(line, id)
				if found {
					line = r.Colorize(role, before) + r.Colorize(display.RoleID, id) + r.Colorize(role, after)
				} else {
					line = r.Colorize(role, line)
				}
				if index > 0 {
					line = "  " + line
				}
				if _, err := fmt.Fprintln(w, line); err != nil {
					return err
				}
			}
			if o.Refusal.Next != "" {
				_, err := fmt.Fprintln(w, strings.Join(r.NextStep(role, o.Refusal.Next, width), "\n"))
				return err
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

func finishEpic(cmd *cobra.Command, o donework.Options) error {
	result, err := donework.CloseEpic(o)
	if err != nil {
		var required *persondecision.ReasonRequiredError
		if errors.As(err, &required) {
			return renderHoldFailure(cmd, "task.done", err)
		}
		return renderDoneFailure(cmd, o.TaskID, err)
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteSuccess(cmd.OutOrStdout(), "task.done", map[string]any{"status": result.Status, "decision": result.Decision, "revision": result.Revision}, &cli.Event{ID: result.EventID, OccurredAt: result.Decision.At})
	}
	return writePersonReceipt(cmd, "Closed", o.TaskID, o.Reason, nil)
}

func doneReasonUsage(cmd *cobra.Command, reason string) error {
	return writeGrammarFailure(cmd, "task.done", cli.CodeInvalidArgument, "--reason requires an epic", map[string]any{"argument": "--reason", "value": reason, "allowed": []string{"supply an epic"}})
}
