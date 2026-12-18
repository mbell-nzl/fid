package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/spf13/cobra"
)

func renderIssueError(writer io.Writer, err error) error {
	handled, renderErr := renderJournalReplayError(func(format string, args ...any) error {
		return writeIssueLine(writer, format, args...)
	}, err, "read stopped - manual repair required")
	if handled {
		return renderErr
	}

	var unsupportedKindErr *issues.UnsupportedKindError
	if errors.As(err, &unsupportedKindErr) {
		return writeIssueLine(writer, "error: %s\n", unsupportedKindErr.Error())
	}

	var notFoundErr *issues.NotFoundError
	if errors.As(err, &notFoundErr) {
		return writeIssueLine(writer, "error: %s\n", notFoundErr.Error())
	}

	return writeIssueLine(writer, "error: %s\n", cli.EscapeControlText(err.Error()))
}

func writeIssueLine(writer io.Writer, format string, args ...any) error {
	if _, err := fmt.Fprintf(writer, format, args...); err != nil {
		return fmt.Errorf("write issue output: %w", err)
	}
	return nil
}

func issueCreateParentID(kind, epicID, parentID string) (*string, error) {
	trimmedEpicID := strings.TrimSpace(epicID)
	trimmedParentID := strings.TrimSpace(parentID)

	if trimmedEpicID != "" && trimmedParentID != "" {
		return nil, fmt.Errorf("create issue: --epic and --parent are mutually exclusive")
	}

	switch strings.TrimSpace(kind) {
	case "task":
		if trimmedParentID != "" {
			return nil, fmt.Errorf("create issue: --parent is only valid for subtasks")
		}
		if trimmedEpicID == "" {
			return nil, nil
		}
		return &trimmedEpicID, nil
	case "subtask":
		if trimmedEpicID != "" {
			return nil, fmt.Errorf("create issue: --epic is only valid for tasks")
		}
		if trimmedParentID == "" {
			return nil, nil
		}
		return &trimmedParentID, nil
	default:
		if trimmedEpicID != "" {
			return nil, fmt.Errorf("create issue: --epic is only valid for tasks")
		}
		if trimmedParentID != "" {
			return nil, fmt.Errorf("create issue: --parent is only valid for subtasks")
		}
		return nil, nil
	}
}

func issueCreateOptionalInt(cmd *cobra.Command, flagName string, value int) *int {
	if !cmd.Flags().Changed(flagName) {
		return nil
	}
	result := value
	return &result
}

func issueCreateOptionalString(cmd *cobra.Command, flagName, value string) *string {
	if !cmd.Flags().Changed(flagName) {
		return nil
	}
	return &value
}

func issueOptionalStringSlice(cmd *cobra.Command, flagName string, values []string) *[]string {
	if !cmd.Flags().Changed(flagName) {
		return nil
	}
	result := slices.Clone(values)
	return &result
}

// Write receipts directly, without paging. Wrap the escaped result before
// colouring it, keeping the receipt's verb and ID together on the first line.
func writeIssueReceipt(cmd *cobra.Command, verb, id, result string, role display.Role, changes ...issues.FieldChange) error {
	return newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout()).write(func(w io.Writer, r display.Renderer, width int) error {
		header := r.Receipt(verb, id, "")
		if result != "" {
			parts := display.Wrap(cli.EscapeControlText(result), width-display.VisibleWidth(header)-3, width-2)
			header += r.Colorize(display.RoleSuccess, " · ") + r.Colorize(role, parts[0])
			for _, part := range parts[1:] {
				header += "\n  " + r.Colorize(role, part)
			}
		}
		if err := writeIssueLine(w, "%s\n", header); err != nil {
			return err
		}
		for _, change := range changes {
			text := fmt.Sprintf("%s %s → %s", issueUpdateFieldLabel(change.Field), issueUpdateValue(change.From), issueUpdateValue(change.To))
			var keep []string
			if change.Field == "spec_md_path" {
				keep = []string{cli.EscapeControlText(issueUpdateValue(change.From)), cli.EscapeControlText(issueUpdateValue(change.To))}
			}
			for _, line := range display.Wrap(cli.EscapeControlText(text), width-2, width-2, keep...) {
				if err := writeIssueLine(w, "  %s\n", line); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func issueUpdateFieldLabel(field string) string {
	switch field {
	case "spec_md_path":
		return "spec-md"
	case "owner_role":
		return "owner-role"
	case "owner_actor":
		return "owner-actor"
	default:
		return field
	}
}

func issueUpdateValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return "(none)"
	case string:
		return fmt.Sprintf("%q", typed)
	case []string:
		return "[" + strings.Join(typed, ", ") + "]"
	default:
		return fmt.Sprintf("%v", typed)
	}
}
