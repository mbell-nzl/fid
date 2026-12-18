package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/spf13/cobra"
)

func writeFailure(cmd *cobra.Command, jsonMode bool, operation string, cause error, code cli.Code, message string, subject *cli.Subject, details map[string]any) error {
	failure, err := cli.NewFailure(code, message, subject, details)
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), operation, failure, cause)
	}
	return writeHumanFailure(cmd, operation, failure, cause)
}

func renderHumanFailure(cmd *cobra.Command, operation string, failure cli.Failure, causes ...error) error {
	parts := cli.HumanFailureParts(operation, cmd.CommandPath(), failure, cmd.Flags().Lookup("input") != nil)
	keep := []string{}
	for name, value := range failure.Details {
		if text, ok := value.(string); ok && (name == "path" || name == "id" || name == "ref" ||
			strings.HasSuffix(name, "_path") || strings.HasSuffix(name, "_file") || strings.HasSuffix(name, "_id") || name == "worktree") {
			keep = append(keep, text)
		}
	}
	for _, cause := range causes {
		var unavailable *journal.LockUnavailableError
		if errors.As(cause, &unavailable) && unavailable.RecoveryGuidance != "" {
			// This typed span includes a copyable shell command, with quoted
			// substitutions for unsafe path bytes. Prose wrapping would break it.
			keep = append(keep, unavailable.RecoveryGuidance)
		}
	}
	return renderHumanFailureParts(cmd, parts, keep...)
}

func renderHumanFailureParts(cmd *cobra.Command, parts cli.HumanFailureText, keep ...string) error {
	if cmd.Root().Context() == nil {
		cmd.Root().SetContext(context.Background())
	}
	output := newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.ErrOrStderr())
	return output.write(func(w io.Writer, r display.Renderer, width int) error {
		lines := r.RefusalSummary(parts.Summary, width, keep...)
		code, evidence, _ := strings.Cut(strings.TrimPrefix(parts.Reason, "reason: "), "; ")
		lines = append(lines, r.RefusalReason(code, evidence, width, keep...)...)
		if parts.Next != "" {
			lines = append(lines, r.NextStep(display.RoleError, parts.Next, width, keep...)...)
		}
		_, err := fmt.Fprintln(w, strings.Join(lines, "\n"))
		return err
	})
}

// Diagnostics keep their raw JSON successes and original errors (exit 7).
// Only their human refusal presentation uses the shared failure parts.
func renderDiagnosticFailure(cmd *cobra.Command, cause error, code cli.Code, details map[string]any, next string, keep ...string) error {
	failure := cli.Failure{Code: code, Message: cause.Error(), Details: details}
	parts := cli.HumanFailureParts(leafOperation(cmd), cmd.CommandPath(), failure, false)
	parts.Next = next
	return renderHumanFailureParts(cmd, parts, keep...)
}

func diagnosticExactArg(name string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		cause := cobra.ExactArgs(1)(cmd, args)
		if cause == nil {
			return nil
		}
		if err := renderDiagnosticFailure(cmd, cause, cli.CodeInvalidArgument, map[string]any{
			"argument": name, "allowed": []string{"<" + name + ">"},
		}, ""); err != nil {
			return err
		}
		return cause
	}
}

func renderDiagnosticError(cmd *cobra.Command, cause error) error {
	// Keep all diagnostic replay evidence, including parse errors and the
	// expected/actual maps, which are richer than the canonical failure details.
	var corrupt *journal.CorruptJournalError
	var conflict *journal.PreconditionConflictError
	var summary, file string
	var evidence []string
	switch {
	case errors.As(cause, &corrupt):
		file = corrupt.File
		summary = fmt.Sprintf("malformed journal entry at %s:%d", file, corrupt.Line)
		evidence = []string{fmt.Sprintf("parse error: %v", corrupt.Err)}
	case errors.As(cause, &conflict):
		file = conflict.File
		summary = fmt.Sprintf("replay precondition conflict at %s:%d", file, conflict.Line)
		evidence = []string{
			fmt.Sprintf("event: %s (%s)", conflict.EventID, conflict.EventType),
			fmt.Sprintf("entity: %s pk=%s", conflict.Table, formatJournalMap(conflict.PK)),
			"expected: " + formatJournalMap(conflict.Expected),
			"actual: " + formatJournalMap(conflict.Actual),
		}
	default:
		return renderDiagnosticFailure(cmd, cause, cli.CodeInternalError, nil, "")
	}
	if err := renderHumanFailureParts(cmd, cli.HumanFailureText{
		Summary: cli.EscapeControlText(summary), Reason: "reason: " + string(cli.CodeJournalReplayStopped),
	}, file); err != nil {
		return err
	}
	output := newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.ErrOrStderr())
	return output.write(func(w io.Writer, r display.Renderer, width int) error {
		for _, detail := range evidence {
			if _, err := fmt.Fprintln(w, r.Colorize(display.RoleError, "  "+cli.EscapeControlText(detail))); err != nil {
				return err
			}
		}
		_, err := fmt.Fprintln(w, strings.Join(r.NextStep(display.RoleError, "read stopped - manual repair required", width), "\n"))
		return err
	})
}
