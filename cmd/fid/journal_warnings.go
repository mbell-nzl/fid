package main

import (
	"context"
	"fmt"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/spf13/cobra"
)

type journalWarningsKey struct{}

// Preview before the domain command can replace the projection, including
// refusal paths where malformed edited history prevents the rebuild.
func withJournalWarnings(cmd *cobra.Command, root string) (string, error) {
	if cmd.Context().Value(journalWarningsKey{}) != nil {
		return root, nil
	}
	cmd.SetContext(context.WithValue(cmd.Context(), journalWarningsKey{}, true))
	files, err := journal.AppliedHistoryChanges(root)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return root, nil
	}
	action := "rebuilding projection"
	if rootCommandKey(cmd) == "journal inspect" {
		// Inspection reads the journal directly without refreshing SQLite.
		action = "projection needs rebuilding"
	}
	warnings := make([]string, 0, len(files))
	for _, file := range files {
		warnings = append(warnings, fmt.Sprintf("applied journal file %s changed; %s", file, action))
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return "", err
	}
	if jsonMode {
		cmd.SetOut(&cli.WarningWriter{Writer: cmd.OutOrStdout(), Warnings: warnings})
		cmd.SetErr(&cli.WarningWriter{Writer: cmd.ErrOrStderr(), Warnings: warnings})
	} else {
		for _, warning := range warnings {
			if _, err := fmt.Fprintln(cmd.ErrOrStderr(), "warning: "+cli.EscapeControlText(warning)); err != nil {
				return "", fmt.Errorf("write journal warning: %w", err)
			}
		}
	}
	return root, nil
}
