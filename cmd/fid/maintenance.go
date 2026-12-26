package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/maintenance"
	"github.com/mbell-nzl/fid/internal/project"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

var errMaintenanceCheckFailed = errors.New("maintenance check found integrity divergence")

type maintenanceCheckResult struct {
	Status   string                `json:"status"`
	Errors   []maintenance.Finding `json:"errors"`
	Warnings []maintenance.Finding `json:"warnings"`
	Info     maintenance.Info      `json:"info"`
}

func init() {
	rootFlagCapabilities["maintenance check"] = rootFlagCapability{Project: true, JSON: true}
	rootFlagCapabilities["maintenance vacuum"] = rootFlagCapability{Project: true, JSON: true}
}

func newMaintenanceCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "maintenance",
		Short: "Inspect and maintain the derived projection",
	}
	cmd.AddCommand(newMaintenanceCheckCommand())
	cmd.AddCommand(newAcceptBuildCommand())
	cmd.AddCommand(newMaintenanceVacuumCommand())
	return cmd
}

func newMaintenanceVacuumCommand() *cobra.Command {
	var actor string

	cmd := &cobra.Command{
		Use:   "vacuum",
		Short: "Compact the derived SQLite projection without changing the journal",
		Args:  canonicalNoArgs("maintenance.vacuum"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return renderMaintenanceVacuumUnavailable(cmd)
		},
	}
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the change to this actor")
	cmd.SetFlagErrorFunc(canonicalFlagError("maintenance.vacuum"))
	return cmd
}

func renderMaintenanceVacuumUnavailable(cmd *cobra.Command) error {
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	if jsonMode {
		return writeCapabilityUnavailable(cmd, "maintenance.vacuum", "telemetry.trajectory.v1", 25)
	}
	failure, err := cli.NewFailure(cli.CodeCapabilityUnavailable, "capability is unavailable",
		&cli.Subject{Type: cli.SubjectCapability, ID: "telemetry.trajectory.v1"},
		map[string]any{"capability_id": "telemetry.trajectory.v1", "available": false, "owner_phase": 25})
	if err != nil {
		return err
	}
	parts := cli.HumanFailureParts("maintenance.vacuum", cmd.CommandPath(), failure, false)
	parts.Summary = "maintenance vacuum is unavailable; compacting the projection is not implemented"
	if err := renderHumanFailureParts(cmd, parts); err != nil {
		return err
	}
	return cli.NewFailureError(failure, fmt.Errorf("capability %q is unavailable", "telemetry.trajectory.v1"))
}

func newMaintenanceCheckCommand() *cobra.Command {
	var warnAsError bool

	cmd := &cobra.Command{
		Use:   "check",
		Short: "Validate the journal and audit projected workspace integrity",
		Args:  canonicalNoArgs("maintenance.check"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			jsonMode, err := readJSONMode(cmd)
			if err != nil {
				return err
			}
			workspaceRoot, err := maintenanceCheckWorkspaceRoot(cmd)
			if err != nil {
				return renderMaintenanceCheckError(cmd, err)
			}
			paths := config.WorkspacePathsForRoot(workspaceRoot)
			result, err := maintenance.CheckJournal(paths.JournalDir, fidmigrations.FS)
			if err != nil {
				return renderMaintenanceCheckError(cmd, err)
			}
			if len(result.Errors) == 0 {
				result, err = maintenanceCheckProjection(cmd, workspaceRoot)
				if err != nil {
					return renderMaintenanceCheckError(cmd, err)
				}
			}

			response := maintenanceCheckResponse(result, warnAsError)
			if response.Status == "fail" {
				return renderMaintenanceDivergence(cmd, response)
			}
			if jsonMode {
				return cli.WriteSuccess(cmd.OutOrStdout(), "maintenance.check", maintenanceResultMap(response), nil)
			}
			return renderMaintenanceSuccess(cmd, response)
		},
	}

	cmd.Flags().BoolVar(&warnAsError, "warn-as-error", false, "Promote warning findings to a failing outcome")
	cmd.SetFlagErrorFunc(canonicalFlagError("maintenance.check"))
	return cmd
}

func renderMaintenanceSuccess(cmd *cobra.Command, result maintenanceCheckResult) error {
	output := newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.OutOrStdout())
	return output.write(func(w io.Writer, r display.Renderer, width int) error {
		summary := r.Receipt("Checked maintenance", "", result.Status)
		if result.Status == "warn" {
			summary = strings.Join(r.Warning("Maintenance check: warn", width), "\n")
		}
		if err := writeIssueLine(w, "%s\n", summary); err != nil {
			return err
		}
		return writeMaintenanceFindings(w, r, width, result.Warnings, false)
	})
}

func maintenanceCheckProjection(cmd *cobra.Command, root string) (maintenance.Result, error) {
	if _, err := withJournalWarnings(cmd, root); err != nil {
		return maintenance.Result{}, err
	}
	if _, err := journal.EnsureProjectionFresh(root, fidmigrations.FS); err != nil {
		return maintenance.Result{}, err
	}
	paths := config.WorkspacePathsForRoot(root)
	conn, err := fiddb.Open(paths.DatabasePath)
	if err != nil {
		return maintenance.Result{}, err
	}
	defer func() { _ = conn.Close() }()
	return maintenance.Check(maintenance.CheckOptions{DB: conn, JournalDir: paths.JournalDir})
}

func maintenanceCheckWorkspaceRoot(cmd *cobra.Command) (string, error) {
	workingDirectory, err := commandWorkingDirectory(cmd)
	if err != nil {
		return "", err
	}
	projectPath, err := rebuildProjectCandidate(cmd, workingDirectory)
	if err != nil {
		return "", err
	}
	root, err := project.Resolve(projectPath)
	if err != nil {
		return "", err
	}
	return root, nil
}

func maintenanceCheckResponse(result maintenance.Result, warnAsError bool) maintenanceCheckResult {
	response := maintenanceCheckResult{Errors: result.Errors, Warnings: result.Warnings, Info: result.Info}
	if len(result.Errors) > 0 || warnAsError && len(result.Warnings) > 0 {
		response.Status = "fail"
		return response
	}
	if len(result.Warnings) > 0 {
		response.Status = "warn"
		return response
	}
	response.Status = "pass"
	return response
}

func maintenanceResultMap(result maintenanceCheckResult) map[string]any {
	return map[string]any{
		"status": result.Status, "errors": findingsMap(result.Errors), "warnings": findingsMap(result.Warnings),
		"info": map[string]any{"issue_count": result.Info.IssueCount, "recent_activity_7d": result.Info.RecentActivity},
	}
}

func findingsMap(findings []maintenance.Finding) []map[string]any {
	result := make([]map[string]any, 0, len(findings))
	for _, finding := range findings {
		result = append(result, map[string]any{"check": finding.Check, "message": finding.Message, "entity_id": finding.EntityID})
	}
	return result
}

func renderMaintenanceDivergence(cmd *cobra.Command, result maintenanceCheckResult) error {
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	failure, err := cli.NewFailure(cli.CodeProjectionDivergence, "maintenance check found integrity divergence", nil, maintenanceResultMap(result))
	if err != nil {
		return err
	}
	if !jsonMode {
		if err := renderHumanFailure(cmd, "maintenance.check", failure); err != nil {
			return err
		}
		output := newHumanOutput(cmd, commandDisplayEnvironment(cmd), cmd.ErrOrStderr())
		if err := output.write(func(w io.Writer, r display.Renderer, width int) error {
			if err := writeMaintenanceFindings(w, r, width, result.Errors, true); err != nil {
				return err
			}
			return writeMaintenanceFindings(w, r, width, result.Warnings, false)
		}); err != nil {
			return err
		}
		return cli.NewFailureError(failure, errMaintenanceCheckFailed)
	}
	return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), "maintenance.check", failure, errMaintenanceCheckFailed)
}

func writeMaintenanceFindings(writer io.Writer, r display.Renderer, width int, findings []maintenance.Finding, isError bool) error {
	for _, finding := range findings {
		summary := finding.Check + " · " + finding.EntityID + ": " + finding.Message
		lines := r.Warning(summary, width, finding.EntityID)
		if isError {
			lines = r.RefusalSummary(summary, width, finding.EntityID)
		}
		if err := writeIssueLine(writer, "%s\n", strings.Join(lines, "\n")); err != nil {
			return err
		}
	}
	return nil
}

func renderMaintenanceCheckError(cmd *cobra.Command, cause error) error {
	if refused := renderRepositoryRefusal(cmd, cause); refused != nil {
		return refused
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	failure, err := maintenanceCheckFailure(cmd, cause)
	if err != nil {
		return err
	}
	if !jsonMode {
		return writeHumanFailure(cmd, "maintenance.check", failure, cause)
	}
	return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), "maintenance.check", failure, cause)
}

func maintenanceCheckFailure(cmd *cobra.Command, cause error) (cli.Failure, error) {
	if errors.Is(cause, project.ErrNotFound) {
		workingDirectory, err := commandWorkingDirectory(cmd)
		if err != nil {
			return cli.Failure{}, err
		}
		projectPath, err := rebuildProjectCandidate(cmd, workingDirectory)
		if err != nil {
			return cli.Failure{}, err
		}
		return cli.NewFailure(cli.CodeProjectNotFound, "fid project was not found", &cli.Subject{Type: cli.SubjectProject, ID: projectPath}, map[string]any{"path": projectPath})
	}
	if failure, handled, err := journalReplayFailure(cause); err != nil {
		return cli.Failure{}, err
	} else if handled {
		return failure, nil
	}
	var limit *maintenance.ResultLimitExceededError
	if errors.As(cause, &limit) {
		return cli.NewFailure(cli.CodeResultLimitExceeded, "maintenance findings exceed their collection limit", nil, map[string]any{
			"collection": limit.Collection, "limit": limit.Limit, "observed": limit.Observed,
		})
	}
	return cli.NewFailure(cli.CodeInternalError, "maintenance check failed", nil, map[string]any{})
}
