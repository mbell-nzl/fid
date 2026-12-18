package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/checkrun"
	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/holdwork"
	"github.com/mbell-nzl/fid/internal/persondecision"
	"github.com/mbell-nzl/fid/internal/policy"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() { rootFlagCapabilities["check"] = rootFlagCapability{Project: true, JSON: true} }

func newCheckCommand() *cobra.Command {
	var hold, actor, key string
	cmd := &cobra.Command{Use: "check [name]...", Short: "Execute checks for the held task; defaults to the lane's required checks.", RunE: func(cmd *cobra.Command, args []string) error {
		for _, flag := range []string{"hold", "actor", "idempotency-key"} {
			if err := requireCanonicalFlag(cmd, "check.execute", flag); err != nil {
				return err
			}
		}
		root, err := rebuildWorkspaceRoot(cmd)
		if err != nil {
			return renderCheckFailure(cmd, err)
		}
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		options := checkrun.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, HoldID: hold, Actor: actor, IdempotencyKey: key, Names: args, Clock: commandDisplayEnvironment(cmd).now, Version: checkrun.Version()}
		lines := map[string]string{}
		if jsonMode {
			// After also receives the original receipts on a same-key retry.
			options.After = func(record checkrecord.Record) error {
				lines[record.Start.ID] = record.Result.LastOutputLine()
				return nil
			}
		} else {
			setHumanCheckOutput(cmd, &options)
		}
		ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		response, err := checkrun.Run(ctx, options)
		if err != nil {
			if jsonMode {
				err = withCheckOutput(err, response, lines)
			}
			return renderCheckFailure(cmd, err)
		}
		if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "check.execute", map[string]any{"task_id": response.TaskID, "checks": checkSummaries(response.Checks, lines)}, &cli.Event{ID: response.EventID, OccurredAt: response.OccurredAt})
		}
		if len(response.Checks) == 0 {
			output := newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout())
			return output.write(func(w io.Writer, r display.Renderer, _ int) error {
				_, err := fmt.Fprintln(w, r.Receipt("No checks required for "+laneLabel(response.Lane), "", ""))
				return err
			})
		}
		return nil
	}}
	cmd.Flags().StringVar(&hold, "hold", "", "The hold ID for this session")
	cmd.Flags().StringVar(&actor, "actor", "", "Actor attribution")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Retry key")
	return cmd
}

func setHumanCheckOutput(cmd *cobra.Command, options *checkrun.Options) {
	environment := commandDisplayEnvironment(cmd)
	stdout := newHumanOutput(cmd, environment, cmd.OutOrStdout())
	stderr := newHumanOutput(cmd, environment, cmd.ErrOrStderr())
	options.Waiting = func(message string) error {
		return stderr.write(func(w io.Writer, r display.Renderer, width int) error {
			_, err := fmt.Fprintln(w, strings.Join(r.Warning(message, width, checkWaitPaths(message)...), "\n"))
			return err
		})
	}
	options.Before = func(name string) error {
		return stdout.write(func(w io.Writer, r display.Renderer, width int) error {
			message := cli.EscapeControlText("Checking " + name + "…")
			for index, line := range display.Wrap(message, width-2, width-2) {
				if index == 0 {
					line = r.Line(display.RoleNormal, display.SymbolStarted, line)
				} else {
					line = "  " + r.Colorize(display.RoleNormal, line)
				}
				if _, err := fmt.Fprintln(w, line); err != nil {
					return err
				}
			}
			return nil
		})
	}
	options.After = func(record checkrecord.Record) error { return writeCheckResult(stdout, record) }
	options.Warning = func(message string) error {
		return stdout.write(func(w io.Writer, r display.Renderer, width int) error {
			_, err := fmt.Fprintln(w, strings.Join(r.Warning(strings.TrimPrefix(message, "⚠ "), width), "\n"))
			return err
		})
	}
	if display.IsTerminal(cmd.OutOrStdout()) {
		options.Output = &checkOutput{writer: cmd.OutOrStdout()}
	}
}

// The slot callback supplies prose rather than structured holders. Its fixed
// separators identify the worktree spans so wrapping keeps paths with spaces.
func checkWaitPaths(message string) []string {
	paths := []string{}
	for index, part := range strings.Split(message, "; held by ") {
		_, path, ok := strings.Cut(part, " in ")
		if !ok {
			continue
		}
		if index == 0 {
			path = strings.TrimSuffix(path, " waiting for a check slot")
		} else if end := strings.LastIndex(path, " since "); end >= 0 {
			path = path[:end]
		}
		paths = append(paths, path)
	}
	return paths
}

type checkOutputSummary struct {
	checkrecord.Summary
	LastOutputLine string `json:"last_output_line"`
}

func checkSummaries(checks []checkrecord.Summary, lines map[string]string) []checkOutputSummary {
	summaries := make([]checkOutputSummary, 0, len(checks))
	for _, check := range checks {
		summaries = append(summaries, checkOutputSummary{Summary: check, LastOutputLine: lines[check.ID]})
	}
	return summaries
}

// Add output evidence at the CLI boundary so historical keyed failures keep
// their original persisted shape and failure envelopes still have no result.
func withCheckOutput(cause error, response checkrecord.Response, lines map[string]string) error {
	var refused *checkrecord.Refusal
	if !errors.As(cause, &refused) || (refused.Code != "check-unsuccessful" && refused.Code != "check-not-qualified") {
		return cause
	}
	failure := *refused
	failure.Details = make(map[string]any, len(refused.Details)+1)
	for key, value := range refused.Details {
		failure.Details[key] = value
	}
	checks := make([]map[string]any, 0, len(response.Checks))
	for _, check := range response.Checks {
		checks = append(checks, map[string]any{"id": check.ID, "name": check.Name, "outcome": check.Outcome, "last_output_line": lines[check.ID]})
	}
	failure.Details["checks"] = checks
	return &failure
}

func renderCheckFailure(cmd *cobra.Command, cause error) error {
	return renderCheckOperationFailure(cmd, "check.execute", cause)
}

func renderCheckOperationFailure(cmd *cobra.Command, operation string, cause error) error {
	var invalid *config.InvalidConfigError
	if errors.As(cause, &invalid) {
		cause = &checkrecord.Refusal{Code: "invalid-argument", Message: invalid.Error(), Details: map[string]any{"argument": invalid.Path, "value": nil, "allowed": []string{"valid user configuration"}}}
	}
	var refused *checkrecord.Refusal
	var failure cli.Failure
	var err error
	if errors.As(cause, &refused) {
		var subject *cli.Subject
		if refused.TaskID != "" {
			subject = &cli.Subject{Type: cli.SubjectIssue, ID: refused.TaskID}
		}
		failure, err = cli.NewFailure(cli.Code(refused.Code), cli.BoundedMessage(refused.Message), subject, refused.Details)
		failure.NextAction = refused.Next
	} else {
		var holdRefusal *holdwork.Refusal
		var source *policy.SourceError
		var denied *persondecision.DeniedError
		if errors.As(cause, &holdRefusal) || errors.As(cause, &source) || errors.As(cause, &denied) {
			return renderHoldFailure(cmd, operation, cause)
		}
		if refusal := renderRepositoryRefusal(cmd, cause); refusal != nil {
			return refusal
		}
		failure, err = issueMutationFailure(cmd, operation, "", cause)
		if err == nil && failure.Code == cli.CodeInvalidArgument {
			failure, err = cli.NewFailure(cli.CodeInternalError, cli.BoundedMessage("check failed: "+cause.Error()), nil, map[string]any{})
		}
	}
	if err != nil {
		return err
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), operation, failure, cause)
	}
	return writeHumanFailure(cmd, operation, failure, cause)
}

var checkReasonText = map[string]string{"tree-dirty": "the tree had uncommitted changes", "tree-changed": "the tree changed", "ownership-lost": "ownership was lost", "artifact-not-kept": "a listed file wasn't kept"}

func writeCheckResult(output humanOutput, record checkrecord.Record) error {
	result := record.Result
	message := "✗ " + record.Start.Name + " " + result.Outcome
	role := display.RoleError
	if result.Outcome == "passed" {
		message = "✓ " + record.Start.Name + " passed · counts for hand-off"
		role = display.RoleSuccess
		if !result.Counts {
			reasons := []string{}
			for _, reason := range result.Reasons {
				reasons = append(reasons, checkReasonText[reason])
			}
			message = "⚠ " + record.Start.Name + " passed, but doesn't count: " + strings.Join(reasons, ", ")
			role = display.RoleWarning
		}
	}
	return output.write(func(w io.Writer, r display.Renderer, width int) error {
		lines := display.Wrap(cli.EscapeControlText(message), width, width-2)
		for index, line := range lines {
			if index > 0 {
				line = "  " + line
			}
			if _, err := fmt.Fprintln(w, r.Colorize(role, line)); err != nil {
				return err
			}
		}
		for _, file := range result.Artifacts {
			path := cli.EscapeControlText(file.Path)
			for _, line := range display.Wrap("Kept "+path, width-2, width-2, path) {
				if _, err := fmt.Fprintln(w, "  "+line); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// checkOutput retains split UTF-8 characters while escaping terminal controls.
// Only line feeds are formatting; the child cannot emit terminal instructions.
type checkOutput struct {
	writer  io.Writer
	pending []byte
}

func (output *checkOutput) Write(data []byte) (int, error) {
	output.pending = append(output.pending, data...)
	var text strings.Builder
	for len(output.pending) > 0 && utf8.FullRune(output.pending) {
		r, size := utf8.DecodeRune(output.pending)
		output.pending = output.pending[size:]
		if r == '\n' {
			text.WriteRune(r)
		} else {
			text.WriteString(cli.EscapeControlText(string(r)))
		}
	}
	_, err := io.WriteString(output.writer, text.String())
	return len(data), err
}
