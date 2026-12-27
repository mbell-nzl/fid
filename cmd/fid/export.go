package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/export"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/project"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["export"] = rootFlagCapability{Project: true, JSON: true}
	rootFlagCapabilities["export create"] = rootFlagCapability{Project: true, JSON: true}
	rootFlagCapabilities["export validate"] = rootFlagCapability{Project: true, JSON: true}
	rootFlagCapabilities["export import"] = rootFlagCapability{JSON: true}
}

func newExportCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "export", Short: "Create and validate portable recovery archives", RunE: func(cmd *cobra.Command, args []string) error {
		return cmd.Help()
	}}
	cmd.AddCommand(newExportCreateCommand(), newExportValidateCommand(), newExportImportCommand())
	return cmd
}

func newExportImportCommand() *cobra.Command {
	var repository, key string
	cmd := &cobra.Command{Use: "import <archive-path>", Short: "Import a portable recovery archive", Args: canonicalExactArgs("export.import", 1), RunE: func(cmd *cobra.Command, args []string) error {
		for _, flag := range []string{"repository", "idempotency-key"} {
			if err := requireCanonicalFlag(cmd, "export.import", flag); err != nil {
				return err
			}
		}
		options := export.ImportOptions{ArchivePath: args[0], RepositoryRoot: repository, MigrationsFS: fidmigrations.FS, IdempotencyKey: key}
		target, err := project.Discover(repository)
		if repositoryRefusalMessage(err) != "" {
			return renderExportError(cmd, "export.import", args[0], err)
		} else if err != nil {
			// Preserve Import's typed conflict for an unusable directory,
			// before resolving the archive path. Otherwise carry the discovery
			// error forward rather than importing into an unverified target.
			if _, targetErr := export.ResolveImportTarget(options); targetErr != nil {
				err = targetErr
			}
			return renderExportError(cmd, "export.import", args[0], err)
		}
		archive, err := checkedArchivePath(args[0])
		if err != nil {
			return renderExportError(cmd, "export.import", args[0], err)
		}
		options.ArchivePath, options.RepositoryRoot = archive, target
		result, err := export.Import(options)
		if err != nil {
			return renderExportError(cmd, "export.import", args[0], err)
		}
		if jsonMode, err := readJSONMode(cmd); err != nil {
			return err
		} else if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "export.import", map[string]any{"import": result}, nil)
		}
		return writePersonReceipt(cmd, "Imported", result.ProjectID, "repository "+result.TargetRoot, nil, result.TargetRoot)
	}}
	cmd.Flags().StringVar(&repository, "repository", "", "Import into this existing empty repository directory")
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Use this import idempotency key")
	cmd.SetFlagErrorFunc(canonicalFlagError("export.import"))
	return cmd
}

func newExportCreateCommand() *cobra.Command {
	var repository string
	cmd := &cobra.Command{Use: "create <archive-path>", Short: "Create a deterministic export archive", Args: canonicalExactArgs("export.create", 1), RunE: func(cmd *cobra.Command, args []string) error {
		workspace, err := issueMutationWorkspaceRoot(cmd)
		if err != nil {
			return renderExportError(cmd, "export.create", args[0], err)
		}
		archive, err := checkedArchivePath(args[0])
		if err != nil {
			return renderExportError(cmd, "export.create", args[0], err)
		}
		_ = repository
		if _, err := journal.EnsureProjectionFresh(workspace, fidmigrations.FS); err != nil {
			return renderExportError(cmd, "export.create", args[0], err)
		}
		result, err := export.Create(export.CreateOptions{WorkspaceRoot: workspace, ArchivePath: archive})
		if err != nil {
			return renderExportError(cmd, "export.create", args[0], err)
		}
		result.ArchivePath = args[0]
		if jsonMode, err := readJSONMode(cmd); err != nil {
			return err
		} else if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "export.create", map[string]any{"export": result}, nil)
		}
		return writePersonReceipt(cmd, "Created export", result.ArchivePath, "digest "+result.ArchiveDigest, []string{result.ArchiveDigest})
	}}
	cmd.Flags().StringVar(&repository, "repository", "", "Use this repository for the export observation")
	cmd.SetFlagErrorFunc(canonicalFlagError("export.create"))
	return cmd
}

func newExportValidateCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "validate <archive-path>", Short: "Validate an export archive without mutation", Args: canonicalExactArgs("export.validate", 1), RunE: func(cmd *cobra.Command, args []string) error {
		archive, err := checkedArchivePath(args[0])
		if err != nil {
			return renderExportError(cmd, "export.validate", args[0], err)
		}
		result, err := export.Validate(export.ValidateOptions{ArchivePath: archive, MigrationsFS: fidmigrations.FS})
		if err != nil {
			return renderExportError(cmd, "export.validate", args[0], err)
		}
		result.ArchivePath = args[0]
		if jsonMode, err := readJSONMode(cmd); err != nil {
			return err
		} else if jsonMode {
			return cli.WriteSuccess(cmd.OutOrStdout(), "export.validate", map[string]any{"validation": result}, nil)
		}
		return writePersonReceipt(cmd, "Validated export", result.ArchivePath, "status "+result.Status, nil)
	}}
	cmd.SetFlagErrorFunc(canonicalFlagError("export.validate"))
	return cmd
}

func checkedArchivePath(path string) (string, error) {
	// Leave blank input for the archive operation's existing validation.
	// Converting it to an absolute path could turn it into a valid name.
	if strings.TrimSpace(path) == "" {
		return path, config.CheckBuildAccess(os.Getenv, path, "")
	}
	archive, err := config.ResolveFileParent(path)
	if err != nil {
		// A missing parent in a registered ledger still needs the build
		// refusal. Other paths keep their ordinary filesystem error.
		if refused := config.CheckBuildAccess(os.Getenv, path, ""); refused != nil {
			return "", refused
		}
		return "", err
	}
	// Preserve the supplied alias for the build guard. An inaccessible
	// protected location can make its relationship to the archive uncertain.
	if err := config.CheckBuildAccess(os.Getenv, path, ""); err != nil {
		return "", err
	}
	if archive != path {
		if err := config.CheckBuildAccess(os.Getenv, archive, ""); err != nil {
			return "", err
		}
	}
	return archive, nil
}

func renderExportError(cmd *cobra.Command, operation, archivePath string, cause error) error {
	if refused := renderRepositoryRefusal(cmd, cause); refused != nil {
		return refused
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	if errors.Is(cause, project.ErrNotFound) {
		failure, err := issueMutationFailure(cmd, operation, "", cause)
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), operation, failure, cause)
		}
		return writeHumanFailure(cmd, operation, failure, cause)
	}
	if failure, handled, err := journalReplayFailure(cause); err != nil {
		return err
	} else if handled {
		if jsonMode {
			return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), operation, failure, cause)
		}
		return writeHumanFailure(cmd, operation, failure, cause)
	}
	var invalid *export.InvalidArchiveError
	if errors.As(cause, &invalid) {
		failure, err := cli.NewFailure(cli.CodeArchiveInvalid, "export archive is invalid", &cli.Subject{Type: cli.SubjectExport, ID: archivePath}, map[string]any{"archive_path": archivePath, "checks": archiveChecks(invalid)})
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), operation, failure, cause)
		}
		return writeArchiveFailure(cmd, operation, failure, invalid, cause)
	}
	var targetConflict *export.ImportTargetConflictError
	if errors.As(cause, &targetConflict) {
		failure, err := cli.NewFailure(cli.CodeImportTargetConflict, "import target conflicts with portable recovery archive", &cli.Subject{Type: cli.SubjectExport, ID: archivePath}, map[string]any{"target_root": targetConflict.TargetRoot, "reason": targetConflict.Reason})
		if err != nil {
			return err
		}
		if jsonMode {
			return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), operation, failure, cause)
		}
		return writeHumanFailure(cmd, operation, failure, cause)
	}
	failure, err := cli.NewFailure(cli.CodeInternalError, "export operation failed", nil, map[string]any{})
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), operation, failure, cause)
	}
	return writeHumanFailure(cmd, operation, failure, cause)
}

// Keep the canonical refusal's safe summary, budgets and typed error, then
// show each check's code and entry. Recorded detail can name removed families
// and stays in JSON. Entry paths remain literal spans.
func writeArchiveFailure(cmd *cobra.Command, operation string, failure cli.Failure, invalid *export.InvalidArchiveError, cause error) error {
	if err := renderHumanFailure(cmd, operation, failure, cause); err != nil {
		return err
	}
	output := newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.ErrOrStderr())
	if err := output.write(func(w io.Writer, r display.Renderer, width int) error {
		for _, check := range invalid.Checks {
			text := "check: " + check.Code
			var keep []string
			if check.Entry != nil {
				text += "; entry=" + *check.Entry
				keep = []string{cli.EscapeControlText(*check.Entry)}
			}
			for _, line := range display.Wrap(cli.EscapeControlText(text), width-2, width-2, keep...) {
				if _, err := fmt.Fprintln(w, r.Colorize(display.RoleError, "  "+line)); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return cli.NewFailureError(failure, cause)
}

// archiveChecks is archive-invalid's checks detail.
func archiveChecks(invalid *export.InvalidArchiveError) []map[string]any {
	checks := make([]map[string]any, 0, len(invalid.Checks))
	for _, item := range invalid.Checks {
		var entry any
		if item.Entry != nil {
			entry = *item.Entry
		}
		checks = append(checks, map[string]any{"code": item.Code, "entry": entry, "detail": item.Detail})
	}
	return checks
}
