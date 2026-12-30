package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/project"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["issue get"] = rootFlagCapability{Project: true, JSON: true}
	rootFlagCapabilities["issue list"] = rootFlagCapability{Project: true, JSON: true}
}

func newIssueGetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Get an issue by ID",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			workspaceRoot, err := rebuildWorkspaceRoot(cmd)
			if err != nil {
				return renderIssueReadError(cmd, jsonMode, "issue.get", err)
			}
			issue, err := issues.ReadIssueDetail(issues.GetOptions{WorkspaceRoot: workspaceRoot, MigrationsFS: fidmigrations.FS, ID: args[0]})
			if err != nil {
				return renderIssueReadError(cmd, jsonMode, "issue.get", err)
			}
			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "issue.get", map[string]any{"issue": issue}, nil)
			}
			return writeIssueReadRows(cmd, []issues.IssueSummary{issue.IssueSummary})
		},
	}
}

func newIssueListCommand() *cobra.Command {
	var kind, status, statusCategory, epicID, lane, search, priorityFilter, order string
	var labels []string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List issues",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			workspaceRoot, err := rebuildWorkspaceRoot(cmd)
			if err != nil {
				return renderIssueReadError(cmd, jsonMode, "issue.list", err)
			}
			priorities, err := issues.ParsePriorityFilter(priorityFilter)
			if err != nil {
				return renderIssueReadError(cmd, jsonMode, "issue.list", err)
			}
			options := issues.ListOptions{
				WorkspaceRoot: workspaceRoot, MigrationsFS: fidmigrations.FS,
				Kind: kind, Status: status, StatusCategory: statusCategory, EpicID: epicID,
				Labels: labels, Lane: lane, Search: search, Priorities: priorities, Order: order,
			}
			items, err := issues.ListIssueSummaries(options)
			if err != nil {
				return renderIssueReadError(cmd, jsonMode, "issue.list", err)
			}
			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "issue.list", map[string]any{"issues": items, "count": len(items)}, nil)
			}
			return writeIssueReadRows(cmd, items)
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "Filter by kind")
	cmd.Flags().StringVar(&status, "status", "", "Filter by exact status")
	cmd.Flags().StringVar(&statusCategory, "status-category", "", "Filter by status category")
	cmd.Flags().StringVar(&epicID, "epic", "", "Filter by parent epic ID")
	cmd.Flags().StringArrayVar(&labels, "label", nil, "Filter by label (repeat to require every label)")
	cmd.Flags().StringVar(&lane, "lane", "", "Filter by recorded task lane (routine, standard, assured)")
	cmd.Flags().StringVar(&search, "search", "", "Match a case-insensitive substring of the title only")
	cmd.Flags().StringVar(&priorityFilter, "priority", "", "Filter by priority list")
	cmd.Flags().StringVar(&order, "order", "", "Order the issues by this field")
	return cmd
}

func writeIssueReadRows(cmd *cobra.Command, items []issues.IssueSummary) error {
	return writeHuman(cmd, commandDisplayEnvironment(cmd), func(w io.Writer, renderer display.Renderer, width int) error {
		if len(items) == 0 {
			_, err := fmt.Fprintln(w, strings.Join(renderer.Muted("No matching issues", width), "\n"))
			return err
		}
		idWidth := 0
		for _, item := range items {
			idWidth = max(idWidth, display.VisibleWidth(cli.EscapeControlText(item.ID)))
		}
		for _, item := range items {
			symbol, role := issueReadMark(item.Kind, item.Status)
			// Lay out plain text first, then colour each span. This keeps the
			// entire cancelled row muted while its ID retains the ID role.
			lines := (display.Renderer{}).ReferenceRow(display.ReferenceRow{
				Symbol: symbol, ID: item.ID, Title: item.Title, Right: display.StateText(item.Status),
				IDWidth: idWidth, Width: width,
			})
			id := cli.EscapeControlText(item.ID)
			for index, line := range lines {
				coloured := renderer.Colorize(role, line)
				if index == 0 {
					before, after, _ := strings.Cut(line, id)
					coloured = renderer.Colorize(role, before) + renderer.Colorize(display.RoleID, id) + renderer.Colorize(role, after)
				}
				if _, err := fmt.Fprintln(w, coloured); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func issueReadMark(kind, status string) (display.Symbol, display.Role) {
	switch status {
	case "done":
		return display.SymbolSuccess, display.RoleSuccess
	case "cancelled":
		return display.SymbolError, display.RoleMuted
	case "in_progress", "in_review", "in_epic":
		return display.SymbolStarted, display.RoleNormal
	}
	if kind == "epic" {
		return display.SymbolEpic, display.RoleNormal
	}
	return display.SymbolUnstarted, display.RoleNormal
}

func readJSONMode(cmd *cobra.Command) (bool, error) {
	return cmd.Root().PersistentFlags().GetBool("json")
}

func renderIssueReadError(cmd *cobra.Command, jsonMode bool, operation string, readErr error) error {
	if refused := renderRepositoryRefusal(cmd, readErr); refused != nil {
		return refused
	}
	failure, err := issueReadFailure(operation, readErr)
	if err != nil {
		return err
	}
	if !jsonMode {
		return writeHumanFailure(cmd, operation, failure, readErr)
	}
	return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), operation, failure, readErr)
}

func issueReadFailure(operation string, readErr error) (cli.Failure, error) {
	if errors.Is(readErr, project.ErrNotFound) {
		return cli.NewFailure(cli.CodeProjectNotFound, "fid project was not found", &cli.Subject{Type: cli.SubjectProject, ID: ""}, map[string]any{"path": ""})
	}
	var notFound *issues.NotFoundError
	if strings.TrimSpace(operation) != "" && errors.As(readErr, &notFound) {
		return cli.NewFailure(cli.CodeIssueNotFound, "issue was not found", &cli.Subject{Type: cli.SubjectIssue, ID: notFound.IssueID}, map[string]any{"id": notFound.IssueID})
	}
	var limit *issues.ResultLimitExceededError
	if errors.As(readErr, &limit) {
		return cli.NewFailure(cli.CodeResultLimitExceeded, "read result exceeds its collection limit", nil, map[string]any{"collection": limit.Collection, "limit": limit.Limit, "observed": limit.Observed})
	}
	if failure, handled, err := journalReplayFailure(readErr); err != nil {
		return cli.Failure{}, err
	} else if handled {
		return failure, nil
	}
	return genericFailure(readErr, cli.CodeInvalidArgument, "invalid issue read argument", nil, map[string]any{"argument": "request", "value": "", "allowed": []string{"accepted issue read input"}})
}
