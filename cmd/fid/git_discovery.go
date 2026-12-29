package main

import (
	"errors"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/spf13/cobra"
)

// discoverWorkspaceRoot returns the top level of the git worktree that holds
// --project, or the working directory, without requiring a ledger there.
func discoverWorkspaceRoot(cmd *cobra.Command) (string, error) {
	workingDirectory, err := commandWorkingDirectory(cmd)
	if err != nil {
		return "", err
	}
	start, err := rebuildProjectCandidate(cmd, workingDirectory)
	if err != nil {
		return "", err
	}
	root, err := project.Discover(start)
	if err != nil {
		return "", err
	}
	return withJournalWarnings(cmd, root)
}

// renderRepositoryRefusal writes the refusal for a project command whose
// discovery, capture or build protection refused, and returns its error. It returns
// nil for other causes so each command's renderer can handle them.
func renderRepositoryRefusal(cmd *cobra.Command, cause error) error {
	message := repositoryRefusalMessage(cause)
	var access *config.BuildAccessError
	var unavailable *project.RepositoryUnavailableError
	var details map[string]any
	switch {
	case errors.As(cause, &access):
		details = map[string]any{"reason": access.Reason, "detail": access.Detail}
	case message != "" && errors.As(cause, &unavailable):
		details = map[string]any{"reason": unavailable.Reason, "detail": unavailable.Detail}
	default:
		return nil
	}
	failure, err := cli.NewFailure(cli.CodeRepositoryUnavailable, cli.BoundedMessage(message), nil, details)
	if err != nil {
		return err
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), leafOperation(cmd), failure, cause)
	}
	return writeHumanFailure(cmd, leafOperation(cmd), failure, cause)
}

// repositoryRefusalMessage returns a recognised repository refusal, or ""
// when cause is not one.
func repositoryRefusalMessage(cause error) string {
	var access *config.BuildAccessError
	switch {
	case errors.As(cause, &access):
		return access.Message
	case project.ChangedDuringCapture(cause):
		return cause.Error()
	case errors.Is(cause, project.ErrNotARepository):
		return "fid needs a git repository"
	case errors.Is(cause, project.ErrUnsafeLedger):
		return "the ledger location is unsafe"
	}
	return ""
}
