package main

import (
	"github.com/mbell-nzl/fid/internal/issues"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
	"github.com/spf13/cobra"
)

func init() {
	rootFlagCapabilities["issue transition"] = rootFlagCapability{Project: true, JSON: true}
}

func newIssueTransitionCommand() *cobra.Command {
	var (
		toState          string
		reason           string
		actor            string
		idempotencyKey   string
		expectedRevision string
	)

	cmd := &cobra.Command{
		Use:   "transition <id>",
		Short: "Transition an issue",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireCanonicalFlag(cmd, "issue.transition", "actor"); err != nil {
				return err
			}
			if toState != "cancelled" {
				if err := requireCanonicalFlag(cmd, "issue.transition", "idempotency-key"); err != nil {
					return err
				}
			}
			if err := requireCanonicalFlag(cmd, "issue.transition", "to"); err != nil {
				return err
			}
			workspaceRoot, err := issueMutationWorkspaceRoot(cmd)
			if err != nil {
				return renderIssueMutationError(cmd, "issue.transition", args[0], err)
			}
			expected, err := issueExpectedRevision(cmd, expectedRevision)
			if err != nil {
				return renderIssueMutationError(cmd, "issue.transition", args[0], err)
			}

			result, err := issues.Transition(issues.TransitionOptions{
				WorkspaceRoot:    workspaceRoot,
				MigrationsFS:     fidmigrations.FS,
				ID:               args[0],
				ToState:          toState,
				Reason:           reason,
				Actor:            actor,
				IdempotencyKey:   idempotencyKey,
				ExpectedRevision: expected,
			})
			if err != nil {
				return renderIssueMutationError(cmd, "issue.transition", args[0], err)
			}

			return renderIssueTransitionSuccess(cmd, result)
		},
	}

	cmd.Flags().StringVar(&reason, "reason", "", "Explain why a person cancels this task or epic")
	cmd.Flags().StringVar(&toState, "to", "", "Move the issue to this workflow state")
	cmd.Flags().StringVar(&expectedRevision, "expected-revision", "", "Require this current issue revision; fid issue get <issue-id> shows it")
	cmd.Flags().StringVar(&actor, "actor", "", "Attribute the change to this actor")
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "Use this idempotency key")
	cmd.SetFlagErrorFunc(issueMutationFlagError("issue.transition"))
	return cmd
}
