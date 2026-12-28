package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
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
	readChanges := journal.AppliedHistoryChanges
	if rootCommandKey(cmd) == "epic report" {
		readChanges = journal.AppliedHistoryChangesReadOnly
	}
	files, err := readChanges(root)
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return root, nil
	}
	action := "rebuilding projection"
	switch rootCommandKey(cmd) {
	case "epic report":
		action = "using a private projection"
	case "journal inspect":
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
		output := newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.ErrOrStderr())
		if err := output.write(func(w io.Writer, r display.Renderer, width int) error {
			for index, warning := range warnings {
				if _, err := fmt.Fprintln(w, strings.Join(r.Warning(warning, width, files[index]), "\n")); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return "", fmt.Errorf("write journal warning: %w", err)
		}
	}
	return root, nil
}
