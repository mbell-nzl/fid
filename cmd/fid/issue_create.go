package main

import (
	"github.com/mbell-nzl/fid/internal/issues"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["issue create"] = rootFlagCapability{Project: true, JSON: true}
}

func newIssueCreateCommand() *cobra.Command {
	var lane string
	var kind string
	var title string
	var summary issueSummaryFlag
	var actor string
	var idempotencyKey string
	var epicID string
	var parentID string
	var priority int
	var sequence int
	var specMDPath string
	var labels []string
	var scheduling string

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an issue",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireCanonicalFlag(cmd, "issue.create", "actor"); err != nil {
				return err
			}
			if err := requireCanonicalFlag(cmd, "issue.create", "idempotency-key"); err != nil {
				return err
			}
			for _, name := range []string{"kind", "title"} {
				if err := requireCanonicalFlag(cmd, "issue.create", name); err != nil {
					return err
				}
			}
			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderIssueMutationError(cmd, "issue.create", "", err)
			}

			issueParentID, err := issueCreateParentID(kind, epicID, parentID)
			if err != nil {
				return renderIssueMutationError(cmd, "issue.create", "", err)
			}

			result, err := issues.Create(issues.CreateOptions{
				WorkspaceRoot: workspaceRoot,
				MigrationsFS:  fidmigrations.FS,
				Kind:          kind, Lane: issueCreateOptionalString(cmd, "lane", lane),
				Title:          title,
				Summary:        issueCreateOptionalString(cmd, "summary", string(summary)),
				Actor:          actor,
				IdempotencyKey: idempotencyKey,
				ParentID:       issueParentID,
				Priority:       issueCreateOptionalInt(cmd, "priority", priority),
				Sequence:       issueCreateOptionalInt(cmd, "sequence", sequence),
				SpecMDPath:     issueCreateOptionalString(cmd, "spec-md", specMDPath),
				Labels:         labels,
				Scheduling:     scheduling,
			})
			if err != nil {
				return renderIssueMutationError(cmd, "issue.create", "", err)
			}

			return renderIssueCreateSuccess(cmd, result)
		},
	}

	cmd.Flags().StringVar(&lane, "lane", "", "Set the task lane: routine, standard or assured")
	cmd.Flags().StringVar(&kind, "kind", "", "Set the issue kind")
	cmd.Flags().StringVar(&title, "title", "", "Set the issue title")
	cmd.Flags().Var(&summary, "summary", "Set the issue summary")
	cmd.Flags().StringVar(&epicID, "epic", "", "Set the parent epic ID")
	cmd.Flags().StringVar(&parentID, "parent", "", "Set the parent task ID")
	cmd.Flags().IntVar(&priority, "priority", 0, "Set the issue priority")
	cmd.Flags().IntVar(&sequence, "sequence", 0, "Set the issue sequence")
	cmd.Flags().StringVar(&specMDPath, "spec-md", "", "Set the spec Markdown path")
	cmd.Flags().StringSliceVar(&labels, "label", nil, "Add this issue label")
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the change to this actor")
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "Use this idempotency key")
	cmd.Flags().StringVar(&scheduling, "scheduling", "", "Set the epic scheduling")
	cmd.SetFlagErrorFunc(issueMutationFlagError("issue.create"))
	return cmd
}
