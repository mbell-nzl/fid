package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/mbell-nzl/fid/internal/bootstrap"
	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/display"
	fidproject "github.com/mbell-nzl/fid/internal/project"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["init"] = rootFlagCapability{Project: true, JSON: true}
}

func newInitCommand() *cobra.Command {
	return newInitCommandWithTerminalCheck(isatty.IsTerminal)
}

func newInitCommandWithTerminalCheck(isTerminal func(uintptr) bool) *cobra.Command {
	var prefix string

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize a fid workspace",
		RunE: func(cmd *cobra.Command, args []string) error {
			workspaceRoot, err := initWorkspaceRoot(cmd)
			if err != nil {
				return renderInitFailure(cmd, workspaceRoot, err)
			}
			if strings.TrimSpace(prefix) == "" {
				prefix = bootstrap.DefaultPrefix(workspaceRoot)
				if err := config.ValidateIssuePrefix(prefix); err != nil {
					return renderInitFailure(cmd, workspaceRoot, &initArgumentError{argument: "prefix", value: prefix, err: err})
				}
			} else if err := config.ValidateIssuePrefix(prefix); err != nil {
				return renderInitFailure(cmd, workspaceRoot, &initArgumentError{argument: "prefix", value: prefix, err: err})
			}

			backupConfigPath, err := initBackupConfigPath(cmd, isTerminal)
			if err != nil {
				return renderInitFailure(cmd, workspaceRoot, err)
			}
			result, err := bootstrap.InitializeWorkspace(bootstrap.InitOptions{
				WorkspaceRoot: workspaceRoot,
				MigrationsFS:  fidmigrations.FS,
				Prefix:        prefix,
			})
			if err != nil {
				return renderInitFailure(cmd, workspaceRoot, err)
			}
			if err := renderInitSuccess(cmd, workspaceRoot, result); err != nil {
				return err
			}
			if err := promptInitBackupTarget(cmd, backupConfigPath); err != nil {
				return renderInitBackupFailure(cmd, err)
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&prefix, "prefix", "", "Set the issue ID prefix")
	return cmd
}

type initArgumentError struct {
	argument string
	value    string
	err      error
}

func (err *initArgumentError) Error() string {
	if err == nil || err.err == nil {
		return "invalid init argument"
	}
	return fmt.Sprintf("invalid init argument %q: %v", err.argument, err.err)
}

func initWorkspaceRoot(cmd *cobra.Command) (string, error) {
	project, err := cmd.Root().PersistentFlags().GetString("project")
	if err != nil {
		return "", fmt.Errorf("read project flag: %w", err)
	}
	workingDirectory, err := commandWorkingDirectory(cmd)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(project) == "" {
		project = workingDirectory
	} else if !filepath.IsAbs(project) {
		project = filepath.Join(workingDirectory, project)
	}
	root, err := filepath.Abs(project)
	if err != nil {
		return "", &initArgumentError{argument: "project", value: project, err: err}
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		if err == nil {
			err = fmt.Errorf("not a directory")
		}
		return root, &initArgumentError{argument: "project", value: project, err: err}
	}
	return fidproject.Discover(root)
}

func renderInitSuccess(cmd *cobra.Command, workspaceRoot string, result bootstrap.InitResult) error {
	jsonMode, err := cmd.Root().PersistentFlags().GetBool("json")
	if err != nil {
		return fmt.Errorf("read json flag: %w", err)
	}
	if jsonMode {
		return cli.WriteSuccess(cmd.OutOrStdout(), "project.init", map[string]any{
			"project": map[string]any{
				"id":           result.ProjectID,
				"issue_prefix": result.Prefix,
				"root":         workspaceRoot,
			},
			"journal_path":          result.JournalPath,
			"project_identity_path": filepath.Join(workspaceRoot, config.ProjectIdentityFileName),
		}, &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt.UTC().Format(time.RFC3339Nano)})
	}
	output := newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout())
	return output.write(func(w io.Writer, r display.Renderer, width int) error {
		ledger := filepath.ToSlash(config.LedgerDir(workspaceRoot)) + "/"
		if err := writeInitLine(w, "%s\n", r.Receipt("Initialized", result.ProjectID, "ledger "+ledger)); err != nil {
			return err
		}
		identity := filepath.Join(workspaceRoot, config.ProjectIdentityFileName)
		return writeInitLine(w, "%s\n", strings.Join(r.NextStep(display.RoleNormal, "Commit "+identity+" to keep this identity in clones", width, identity), "\n"))
	})
}

func renderInitFailure(cmd *cobra.Command, workspaceRoot string, initErr error) error {
	if refused := renderRepositoryRefusal(cmd, initErr); refused != nil {
		return refused
	}
	jsonMode, err := cmd.Root().PersistentFlags().GetBool("json")
	if err != nil {
		return fmt.Errorf("read json flag: %w", err)
	}
	failure, err := initFailure(workspaceRoot, initErr)
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), "project.init", failure, initErr)
	}
	return writeHumanFailure(cmd, "project.init", failure, initErr)
}

func initFailure(workspaceRoot string, initErr error) (cli.Failure, error) {
	var alreadyInitialized *bootstrap.AlreadyInitializedError
	if errors.As(initErr, &alreadyInitialized) {
		return cli.NewFailure(cli.CodeProjectAlreadyInit, "project is already initialized", &cli.Subject{
			Type: cli.SubjectProject,
			ID:   workspaceRoot,
		}, map[string]any{"path": workspaceRoot})
	}
	var argumentErr *initArgumentError
	if errors.As(initErr, &argumentErr) {
		return cli.NewFailure(cli.CodeInvalidArgument, "invalid project initialization argument", nil, map[string]any{
			"argument": argumentErr.argument,
			"value":    argumentErr.value,
			"allowed":  []string{"valid project.init input"},
		})
	}
	var configErr *config.InvalidConfigError
	if errors.As(initErr, &configErr) {
		return cli.NewFailure(cli.CodeInvalidArgument, cli.BoundedMessage(fmt.Sprintf("invalid initialization config: %v", configErr)), nil, map[string]any{
			"argument": configErr.Path,
			"value":    nil,
			"allowed":  []string{"valid project.init configuration"},
		})
	}
	return cli.NewFailure(cli.CodeInternalError, "project initialization failed", nil, map[string]any{})
}

func writeInitLine(writer io.Writer, format string, args ...any) error {
	if _, err := fmt.Fprintf(writer, format, args...); err != nil {
		return fmt.Errorf("write init output: %w", err)
	}
	return nil
}
