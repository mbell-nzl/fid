package main

import (
	"github.com/mbell-nzl/fid/internal/issues"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["issue update"] = rootFlagCapability{Project: true, JSON: true}
}

func newIssueUpdateCommand() *cobra.Command {
	var (
		lane             string
		title            string
		summary          issueSummaryFlag
		clearSummary     bool
		priority         int
		clearPriority    bool
		labels           []string
		specMDPath       string
		clearSpecMD      bool
		actor            string
		idempotencyKey   string
		expectedRevision string
	)

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an issue",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireCanonicalFlag(cmd, "issue.update", "actor"); err != nil {
				return err
			}
			if err := requireCanonicalFlag(cmd, "issue.update", "idempotency-key"); err != nil {
				return err
			}
			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderIssueMutationError(cmd, "issue.update", args[0], err)
			}
			expected, err := issueExpectedRevision(cmd, expectedRevision)
			if err != nil {
				return renderIssueMutationError(cmd, "issue.update", args[0], err)
			}

			result, err := issues.Update(issues.UpdateOptions{
				WorkspaceRoot:    workspaceRoot,
				MigrationsFS:     fidmigrations.FS,
				ID:               args[0],
				Actor:            actor,
				IdempotencyKey:   idempotencyKey,
				Lane:             issueCreateOptionalString(cmd, "lane", lane),
				Title:            issueCreateOptionalString(cmd, "title", title),
				Summary:          issueCreateOptionalString(cmd, "summary", string(summary)),
				ClearSummary:     clearSummary,
				Priority:         issueCreateOptionalInt(cmd, "priority", priority),
				ClearPriority:    clearPriority,
				Labels:           issueOptionalStringSlice(cmd, "labels", labels),
				SpecMDPath:       issueCreateOptionalString(cmd, "spec-md", specMDPath),
				ClearSpecMD:      clearSpecMD,
				ExpectedRevision: expected,
			})
			if err != nil {
				return renderIssueMutationError(cmd, "issue.update", args[0], err)
			}

			return renderIssueUpdateSuccess(cmd, result)
		},
	}

	cmd.Flags().StringVar(&lane, "lane", "", "Set the task lane: routine, standard or assured")
	cmd.Flags().StringVar(&title, "title", "", "Set the new title")
	cmd.Flags().Var(&summary, "summary", "Set the new summary")
	cmd.Flags().BoolVar(&clearSummary, "clear-summary", false, "Clear the issue summary")
	cmd.Flags().IntVar(&priority, "priority", 0, "Set the new priority")
	cmd.Flags().BoolVar(&clearPriority, "clear-priority", false, "Clear the issue priority")
	cmd.Flags().StringSliceVar(&labels, "labels", nil, "Replace the issue labels")
	cmd.Flags().StringVar(&specMDPath, "spec-md", "", "Set the new spec Markdown path")
	cmd.Flags().BoolVar(&clearSpecMD, "clear-spec-md", false, "Clear the spec Markdown path")
	cmd.Flags().StringVar(&expectedRevision, "expected-revision", "", "Require this current issue revision")
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the change to this actor")
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "Use this idempotency key")
	cmd.SetFlagErrorFunc(issueMutationFlagError("issue.update"))
	return cmd
}
