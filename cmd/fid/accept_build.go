package main

import (
	"fmt"
	"path/filepath"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["maintenance accept-build"] = rootFlagCapability{JSON: true}
}

func newAcceptBuildCommand() *cobra.Command {
	var repositories []string
	cmd := &cobra.Command{
		Use:   "accept-build",
		Short: "Accept this installed fid build for protected ledgers and backups",
		Long: "Accept this running fid as the last step of an intentional installation, after replaying a copy of the ledger.\n\n" +
			"Use --protect once per project to add its shared ledger and backup folder to the protected list. " +
			"Later installs keep the list and the previously accepted executable. A clean VCS stamp is required.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			protected, err := installationProjects(cmd, repositories)
			if err != nil {
				return renderAcceptBuildFailure(cmd, err)
			}
			record, err := config.AcceptBuild(protected)
			if err != nil {
				return renderAcceptBuildFailure(cmd, err)
			}
			if jsonMode, err := readJSONMode(cmd); err != nil {
				return err
			} else if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "maintenance.accept-build", map[string]any{"acceptance": record}, nil)
			}
			return writePersonReceipt(cmd, "Accepted fid build", record.Current,
				fmt.Sprintf("digest %s · %d protected ledgers, %d protected backup folders", record.CurrentDigest, len(record.Ledgers), len(record.BackupFolders)), []string{record.CurrentDigest})
		},
	}
	cmd.Flags().StringArrayVar(&repositories, "protect", nil, "Add a project repository to the protected list (repeatable)")
	return cmd
}

func installationProjects(cmd *cobra.Command, repositories []string) ([]config.ProtectedLedger, error) {
	workingDirectory, err := commandWorkingDirectory(cmd)
	if err != nil {
		return nil, err
	}
	protected := make([]config.ProtectedLedger, 0, len(repositories))
	for _, repository := range repositories {
		path := repository
		if !filepath.IsAbs(path) {
			// Preserve parent traversal until the filesystem resolves links.
			path = workingDirectory + string(filepath.Separator) + path
		}
		path, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, fmt.Errorf("resolve protected repository %q: %w", repository, err)
		}
		root, err := project.DiscoverForInstallation(path)
		if err != nil {
			return nil, err
		}
		id, err := config.ReadProjectIdentity(root)
		if err != nil {
			return nil, fmt.Errorf("read backup folder identity for %s: %w", root, err)
		}
		protected = append(protected, config.ProtectedLedger{Path: config.LedgerDir(root), BackupFolder: id})
	}
	return protected, nil
}

func renderAcceptBuildFailure(cmd *cobra.Command, cause error) error {
	if refused := renderRepositoryRefusal(cmd, cause); refused != nil {
		return refused
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	return writeFailure(cmd, jsonMode, "maintenance.accept-build", cause, cli.CodeInternalError,
		cli.BoundedMessage(cause.Error()), nil, map[string]any{})
}
