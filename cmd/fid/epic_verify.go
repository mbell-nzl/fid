package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	for _, leaf := range []string{"epic validation verify", "epic validation pass"} {
		rootFlagCapabilities[leaf] = rootFlagCapability{Project: true, JSON: true}
	}
}

func newEpicEvidenceCommand(action string, terminal func(any) bool) *cobra.Command {
	var o epicwork.Options
	op := "epic.validation." + action
	use, n := action+" <epic>", 1
	if action == "pass" {
		use += " <id>"
		n = 2
	}
	short := "Verify epic checks on the default branch"
	if action == "pass" {
		short = "Record a person's validation pass on the default branch"
	}
	cmd := &cobra.Command{Use: use, Short: short, Args: canonicalExactArgs(op, n), RunE: func(cmd *cobra.Command, args []string) error {
		required := []string{"actor"}
		if action == "verify" {
			required = append(required, "idempotency-key")
		} else {
			required = append(required, "reason")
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
		jsonMode, err := readJSONMode(cmd)
		if err != nil {
			return err
		}
		o.WorkspaceRoot, o.MigrationsFS, o.EpicID, o.Clock = root, fidmigrations.FS, args[0], commandDisplayEnvironment(cmd).now
		var r epicwork.Result
		if action == "pass" {
			if !terminal(cmd.InOrStdin()) || !terminal(cmd.ErrOrStderr()) {
				return epicFailure(cmd, op, o.Actor, fmt.Errorf("standard input and standard error must be terminals"))
			}
			o.ValidationID = args[1]
			r, err = epicwork.Pass(o)
		} else {
			ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			if !jsonMode {
				o.Waiting = func(message string) error {
					_, err := fmt.Fprintln(cmd.ErrOrStderr(), cli.EscapeControlText(message))
					return err
				}
			}
			r, err = epicwork.Verify(ctx, o)
		}
		if err != nil {
			return epicFailure(cmd, op, o.Actor, err)
		}
		return writeEpicResult(cmd, op, r, root)
	}}
	cmd.Flags().StringVar(&o.Actor, "actor", "", "Who records the evidence")
	cmd.Flags().StringVar(&o.IdempotencyKey, "idempotency-key", "", "Retry key")
	if action == "pass" {
		cmd.Flags().StringVar(&o.Reason, "reason", "", "Why this validation passed")
	}
	return cmd
}

func writeEpicEvidenceResult(cmd *cobra.Command, op string, result epicwork.Result, root string) error {
	checks, claims, err := epicReceiptClaims(root, result)
	if err != nil {
		return err
	}
	if op == "epic.validation.pass" {
		id := checks[0].ValidationID
		claim := claims[0]
		if checks[0].Landing != nil {
			claim += " · " + checks[0].Commit
		}
		return writePersonReceipt(cmd, "Passed validation", result.EpicID, id+" · "+claim, []string{id})
	}
	if err := writePersonReceipt(cmd, "Recorded verification", result.EpicID, "", nil); err != nil {
		return err
	}
	return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout()).write(func(w io.Writer, r display.Renderer, width int) error {
		if len(checks) == 0 {
			_, err := fmt.Fprintln(w, strings.Join(r.Muted("No check validations", width), "\n"))
			return err
		}
		for index, check := range checks {
			role, mark := display.RoleSuccess, display.SymbolSuccess
			if check.Outcome != "passed" {
				role, mark = display.RoleError, display.SymbolError
			}
			text := fmt.Sprintf("%s %s %s · %s · %s", mark, check.ValidationID, check.Outcome, check.Commit, claims[index])
			for lineIndex, line := range display.Wrap(cli.EscapeControlText(text), width, width-2, cli.EscapeControlText(check.ValidationID), cli.EscapeControlText(check.Commit)) {
				// Layout precedes colour; IDs and full commit references stay whole.
				var coloured strings.Builder
				for _, id := range []string{check.ValidationID, check.Commit} {
					if before, after, found := strings.Cut(line, cli.EscapeControlText(id)); found {
						coloured.WriteString(r.Colorize(role, before))
						coloured.WriteString(r.Colorize(display.RoleID, cli.EscapeControlText(id)))
						line = after
					}
				}
				coloured.WriteString(r.Colorize(role, line))
				line = coloured.String()
				if lineIndex > 0 {
					line = "  " + line
				}
				if _, err := fmt.Fprintln(w, line); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// Claims come from the immutable revisions the result recorded, rather than
// today's active list. Keyed retries still describe edited or removed claims.
// This reader is used only after the canonical JSON result branch.
func epicReceiptClaims(root string, result epicwork.Result) ([]epicplan.Pass, []string, error) {
	checks := result.Checks
	if len(checks) == 0 && result.DecisionID == "" {
		return checks, nil, nil
	}
	q, err := reviewwork.OpenProjection(root)
	if err != nil {
		return nil, nil, fmt.Errorf("read epic receipt: %w", err)
	}
	defer func() { _ = q.Close() }()
	if result.DecisionID != "" {
		var raw string
		if err := q.QueryRow(`SELECT binding_json FROM person_decisions WHERE id=?`, result.DecisionID).Scan(&raw); err != nil {
			return nil, nil, fmt.Errorf("read validation pass receipt: %w", err)
		}
		var pass epicplan.Pass
		if err := json.Unmarshal([]byte(raw), &pass); err != nil {
			return nil, nil, fmt.Errorf("decode validation pass receipt: %w", err)
		}
		checks = []epicplan.Pass{pass}
	}
	claims := make([]string, len(checks))
	for index, check := range checks {
		if err := q.QueryRow(`SELECT claim FROM epic_validation_changes WHERE epic_id=? AND generation=?`, result.EpicID, check.Generation).Scan(&claims[index]); err != nil {
			return nil, nil, fmt.Errorf("read validation claim for receipt: %w", err)
		}
	}
	return checks, claims, nil
}
