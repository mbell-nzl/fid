package main

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/issues"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func newIssueACCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ac",
		Short: "Manage issue acceptance criteria",
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}

	cmd.AddCommand(newIssueACAddCommand())
	cmd.AddCommand(newIssueACListCommand())
	return cmd
}

func newIssueACAddCommand() *cobra.Command {
	var (
		text    string
		ordinal int
		actor   string
		key     string
	)

	cmd := &cobra.Command{
		Use:   "add <issue-id>",
		Short: "Add an acceptance criterion to a task or subtask",
		Args:  canonicalExactArgs("issue.ac.add", 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireCanonicalFlag(cmd, "issue.ac.add", "text"); err != nil {
				return err
			}
			if err := requireCanonicalFlag(cmd, "issue.ac.add", "ordinal"); err != nil {
				return err
			}
			if err := requireCanonicalFlag(cmd, "issue.ac.add", "actor"); err != nil {
				return err
			}
			if err := requireCanonicalFlag(cmd, "issue.ac.add", "idempotency-key"); err != nil {
				return err
			}

			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderIssueMutationError(cmd, "issue.ac.add", args[0], err)
			}

			result, err := issues.AddAcceptanceCriterion(issues.AddAcceptanceCriterionOptions{
				WorkspaceRoot:  workspaceRoot,
				MigrationsFS:   fidmigrations.FS,
				IssueID:        args[0],
				Text:           text,
				Ordinal:        ordinal,
				Actor:          actor,
				IdempotencyKey: key,
			})
			if err != nil {
				return renderIssueMutationError(cmd, "issue.ac.add", args[0], err)
			}

			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "issue.ac.add", map[string]any{
					"acceptance_criterion": map[string]any{"id": result.ID, "issue_id": result.IssueID, "ordinal": result.Ordinal, "text": result.Text},
					"issue_revision":       result.IssueRevision,
					"idempotency_key":      result.IdempotencyKey,
					"replayed":             result.Replayed,
				}, &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt})
			}
			return writeIssueReceipt(cmd, "Added AC", result.ID, fmt.Sprintf("on %s (ordinal %d): %q", result.IssueID, result.Ordinal, result.Text), display.RoleSuccess)
		},
	}

	cmd.Flags().StringVar(&text, "text", "", "Set the acceptance criterion text")
	cmd.Flags().IntVar(&ordinal, "ordinal", 0, "Set the acceptance criterion display order")
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the change to this actor")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Use this idempotency key")
	cmd.SetFlagErrorFunc(canonicalFlagError("issue.ac.add"))
	return cmd
}

func init() {
	rootFlagCapabilities["issue ac add"] = rootFlagCapability{Project: true, JSON: true}
	rootFlagCapabilities["issue ac list"] = rootFlagCapability{Project: true, JSON: true}
}

func newIssueACListCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list <issue-id>",
		Short: "List acceptance criteria for an issue",
		Args:  canonicalExactArgs("issue.ac.list", 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderIssueReadError(cmd, jsonMode, "issue.ac.list", err)
			}

			result, err := issues.ListAcceptanceCriteria(issues.ListAcceptanceCriteriaOptions{
				WorkspaceRoot: workspaceRoot,
				MigrationsFS:  fidmigrations.FS,
				IssueID:       args[0],
			})
			if err != nil {
				return renderIssueReadError(cmd, jsonMode, "issue.ac.list", err)
			}
			if jsonMode {
				criteria := make([]map[string]any, 0, len(result.Criteria))
				for _, criterion := range result.Criteria {
					criteria = append(criteria, map[string]any{"id": criterion.ID, "ordinal": criterion.Ordinal, "text": criterion.Text})
				}
				return cli.WriteSuccess(cmd.OutOrStdout(), "issue.ac.list", map[string]any{"issue_id": result.IssueID, "acceptance_criteria": criteria}, nil)
			}
			return writeHuman(cmd, commandDisplayEnvironment(cmd), func(w io.Writer, renderer display.Renderer, width int) error {
				return writeAcceptanceCriterionRows(w, result.Criteria, renderer, width)
			})
		},
	}
	cmd.SetFlagErrorFunc(canonicalFlagError("issue.ac.list"))

	return cmd
}

func writeAcceptanceCriterionRows(w io.Writer, criteria []issues.AcceptanceCriterion, renderer display.Renderer, width int) error {
	if len(criteria) == 0 {
		_, err := fmt.Fprintln(w, strings.Join(renderer.Muted("No acceptance criteria", width), "\n"))
		return err
	}
	ordinalWidth := 0
	for _, criterion := range criteria {
		ordinalWidth = max(ordinalWidth, len(strconv.Itoa(criterion.Ordinal)))
	}
	indent := strings.Repeat(" ", ordinalWidth+2)
	for index, criterion := range criteria {
		if index > 0 {
			if _, err := fmt.Fprintln(w); err != nil {
				return err
			}
		}
		prefix := renderer.Colorize(display.RoleLabel, fmt.Sprintf("%*d. ", ordinalWidth, criterion.Ordinal))
		for _, line := range display.Wrap(cli.EscapeControlText(criterion.Text), width-len(indent), width-len(indent)) {
			if _, err := fmt.Fprintln(w, prefix+line); err != nil {
				return err
			}
			prefix = indent
		}
	}
	return nil
}
