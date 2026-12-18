package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"

	internalsqlquery "github.com/mbell-nzl/fid/internal/sqlquery"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func newSQLCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sql <query>",
		Short: "Execute a read-only SQL query against the projected database.",
		Args:  diagnosticExactArg("query"),
		RunE: func(cmd *cobra.Command, args []string) error {
			workspaceRoot, err := discoverWorkspaceRoot(cmd)
			if refused := renderRepositoryRefusal(cmd, err); refused != nil {
				return refused
			} else if err != nil {
				return fmt.Errorf("resolve workspace root: %w", err)
			}

			result, err := internalsqlquery.Run(internalsqlquery.Options{
				WorkspaceRoot: workspaceRoot,
				MigrationsFS:  fidmigrations.FS,
				Query:         args[0],
			})
			if err != nil {
				if renderErr := renderSQLCommandError(cmd, err); renderErr != nil {
					return renderErr
				}
				return err
			}

			encoder := json.NewEncoder(cmd.OutOrStdout())
			encoder.SetEscapeHTML(false)
			if err := encoder.Encode(result.Rows); err != nil {
				if renderErr := renderDiagnosticError(cmd, err); renderErr != nil {
					return renderErr
				}
				return err
			}
			return nil
		},
	}

	return cmd
}

func renderSQLCommandError(cmd *cobra.Command, err error) error {
	var rejectedErr *internalsqlquery.RejectionError
	if errors.As(err, &rejectedErr) {
		if writeErr := renderDiagnosticFailure(cmd, err, cli.CodeInvalidArgument, map[string]any{
			"argument": "query", "allowed": []string{"SELECT", "EXPLAIN", "PRAGMA query", "WITH"},
		}, ""); writeErr != nil {
			return writeErr
		}
		output := newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.ErrOrStderr())
		return output.write(func(w io.Writer, r display.Renderer, width int) error {
			// Keep the complete rejected statement, including spaces and controls.
			statement := cli.EscapeControlText(rejectedErr.Statement)
			lines := display.Wrap("rejected: "+statement, width-2, width-2, statement)
			for index, line := range lines {
				lines[index] = r.Colorize(display.RoleError, "  "+line)
			}
			_, err := fmt.Fprintln(w, strings.Join(lines, "\n"))
			return err
		})
	}
	return renderDiagnosticError(cmd, err)
}
