package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/spf13/cobra"
)

func issueMutationWorkspaceRoot(cmd *cobra.Command) (string, error) {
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
	return withJournalWarnings(cmd, root)
}

func issueExpectedRevision(cmd *cobra.Command, raw string) (*int, error) {
	if !cmd.Flags().Changed("expected-revision") {
		return nil, nil
	}
	if raw == "" || strings.Trim(raw, "0123456789") != "" {
		return nil, fmt.Errorf("invalid expected revision %q", raw)
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 1 || int64(int(value)) != value {
		return nil, fmt.Errorf("invalid expected revision %q", raw)
	}
	result := int(value)
	return &result, nil
}

func renderIssueCreateSuccess(cmd *cobra.Command, result issues.CreateResult) error {
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteSuccess(cmd.OutOrStdout(), "issue.create", map[string]any{
			"issue": map[string]any{
				"lane": result.Lane, "id": result.ID, "kind": result.Kind, "title": result.Title,
				"status": result.Status, "revision": result.Revision, "summary": result.Summary,
			},
			"idempotency_key": result.IdempotencyKey,
			"replayed":        result.Replayed,
		}, &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt})
	}
	text := fmt.Sprintf("(%s) %q", result.Kind, result.Title)
	if result.Lane != nil {
		text += " · " + laneLabel(*result.Lane)
	}
	return writeIssueReceipt(cmd, "Created", result.ID, text, display.RoleSuccess)
}

func renderIssueUpdateSuccess(cmd *cobra.Command, result issues.UpdateResult) error {
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	if jsonMode {
		changes := make([]map[string]any, 0, len(result.Changes))
		for _, change := range result.Changes {
			changes = append(changes, map[string]any{"field": change.Field, "from": change.From, "to": change.To})
		}
		return cli.WriteSuccess(cmd.OutOrStdout(), "issue.update", map[string]any{
			"issue":           map[string]any{"id": result.ID, "revision": result.Revision, "summary": result.Summary},
			"changes":         changes,
			"idempotency_key": result.IdempotencyKey,
			"replayed":        result.Replayed,
		}, &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt})
	}
	summary := "no changes"
	if count := len(result.Changes); count == 1 {
		summary = "1 field changed"
		if result.Changes[0].Field == "lane" {
			summary = laneLabel(result.Changes[0].To.(string))
		}
	} else if count > 1 {
		summary = fmt.Sprintf("%d fields changed", count)
	}
	return writeIssueReceipt(cmd, "Updated", result.ID, summary, display.RoleSuccess, result.Changes...)
}

func renderIssueTransitionSuccess(cmd *cobra.Command, result issues.TransitionResult) error {
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	if jsonMode {
		return cli.WriteSuccess(cmd.OutOrStdout(), "issue.transition", map[string]any{
			"issue":           map[string]any{"id": result.ID, "revision": result.Revision, "summary": result.Summary},
			"from_state":      result.FromState,
			"decision_id":     result.DecisionID,
			"to_state":        result.ToState,
			"idempotency_key": result.IdempotencyKey,
			"replayed":        result.Replayed,
		}, &cli.Event{ID: result.EventID, OccurredAt: result.OccurredAt})
	}
	if result.DecisionID != nil {
		return writeIssueReceipt(cmd, "Cancelled", result.ID, "", display.RoleSuccess)
	}
	return writeIssueReceipt(cmd, "Transitioned", result.ID, display.StateText(result.FromState)+" → "+display.StateText(result.ToState), display.RoleSuccess)
}

func renderIssueMutationError(cmd *cobra.Command, operation, issueID string, mutationErr error) error {
	if refused := renderRepositoryRefusal(cmd, mutationErr); refused != nil {
		return refused
	}
	jsonMode, err := readJSONMode(cmd)
	if err != nil {
		return err
	}
	failure, err := issueMutationFailure(cmd, operation, issueID, mutationErr)
	if err != nil {
		return err
	}
	if !jsonMode {
		return writeHumanFailure(cmd, operation, failure, mutationErr)
	}
	return cli.WriteFailureAndReturn(cmd.ErrOrStderr(), operation, failure, mutationErr)
}

func issueMutationFlagError(operation string) func(*cobra.Command, error) error {
	return canonicalFlagError(operation)
}

func issueMutationFailure(cmd *cobra.Command, operation, issueID string, mutationErr error) (cli.Failure, error) {
	if errors.Is(mutationErr, project.ErrNotFound) {
		workingDirectory, err := commandWorkingDirectory(cmd)
		if err != nil {
			return cli.Failure{}, err
		}
		path, err := rebuildProjectCandidate(cmd, workingDirectory)
		if err != nil {
			return cli.Failure{}, err
		}
		return cli.NewFailure(cli.CodeProjectNotFound, "fid project was not found", &cli.Subject{Type: cli.SubjectProject, ID: path}, map[string]any{"path": path})
	}
	if failure, handled, err := lockUnavailableFailure(mutationErr); err != nil {
		return cli.Failure{}, err
	} else if handled {
		return failure, nil
	}
	if failure, handled, err := journalReplayFailure(mutationErr); err != nil {
		return cli.Failure{}, err
	} else if handled {
		return failure, nil
	}
	if failure, handled, err := personDecisionFailure(operation, mutationErr); handled || err != nil {
		return failure, err
	}
	var source *policy.SourceError
	if errors.As(mutationErr, &source) {
		failure, err := cli.NewFailure(cli.CodePolicyUnavailable, cli.BoundedMessage(source.Error()), nil, source.Details())
		failure.NextAction = source.NextAction()
		return failure, err
	}
	var move *journal.IssueMoveError
	if errors.As(mutationErr, &move) && move.Authority {
		actor, _ := cmd.Flags().GetString("actor")
		return cli.NewFailure(cli.CodeAuthorityDenied, cli.BoundedMessage(move.Error()), nil, map[string]any{"actor_id": actor, "operation": operation, "required_actions": []string{operation}, "required_capabilities": []string{operation}})
	}
	var laneErr *issues.LaneError
	if errors.As(mutationErr, &laneErr) {
		if laneErr.Kind != "task" {
			return cli.NewFailure(cli.CodeUnsupportedKind, "lanes apply to tasks only", nil, map[string]any{"argument": "kind", "value": laneErr.Kind, "allowed": []string{"task"}})
		}
		return cli.NewFailure(cli.CodeInvalidArgument, laneErr.Error(), nil, map[string]any{"argument": "--lane", "value": laneErr.Lane, "allowed": []string{"routine", "standard", "assured"}})
	}
	var requiredKey *issues.IdempotencyKeyRequiredError
	if errors.As(mutationErr, &requiredKey) {
		return cli.NewFailure(cli.CodeInvalidArgument, requiredKey.Error(), nil, map[string]any{"argument": "--idempotency-key", "value": nil, "allowed": []string{"string"}})
	}
	var idempotency *journal.IdempotencyConflictError
	if errors.As(mutationErr, &idempotency) {
		return cli.NewFailure(cli.CodeIdempotencyConflict, "idempotency key is bound to another request", nil, idempotencyConflictDetails(idempotency))
	}

	var stateConflict *issues.StateConflictError
	if errors.As(mutationErr, &stateConflict) {
		return cli.NewFailure(cli.CodeStateConflict, "issue revision does not match the expected revision", &cli.Subject{Type: cli.SubjectIssue, ID: stateConflict.IssueID}, map[string]any{"expected_revision": stateConflict.ExpectedRevision, "actual_revision": stateConflict.ActualRevision})
	}
	var notFound *issues.NotFoundError
	if errors.As(mutationErr, &notFound) {
		return cli.NewFailure(cli.CodeIssueNotFound, "issue was not found", &cli.Subject{Type: cli.SubjectIssue, ID: notFound.IssueID}, map[string]any{"id": notFound.IssueID})
	}
	var labelNotFound *issues.LabelNotFoundError
	if errors.As(mutationErr, &labelNotFound) {
		return cli.NewFailure(cli.CodeLabelNotFound, "label was not found", &cli.Subject{Type: cli.SubjectLabel, ID: labelNotFound.Label}, map[string]any{"id": labelNotFound.Label})
	}
	var sequenceScheduling *issues.SequenceSchedulingError
	if errors.As(mutationErr, &sequenceScheduling) {
		return cli.NewFailure(cli.CodeInvalidArgument, sequenceScheduling.Error(), nil, map[string]any{"argument": "sequence", "value": strconv.Itoa(sequenceScheduling.Sequence), "allowed": []string{"sequence only for tasks under a sequential epic"}})
	}
	var missingSequence *issues.MissingSequenceError
	if errors.As(mutationErr, &missingSequence) {
		failure, err := cli.NewFailure(cli.CodeMissingSequence, missingSequence.Error(), nil, map[string]any{"argument": "sequence"})
		failure.NextAction = fmt.Sprintf("retry with --sequence %d", missingSequence.NextSequence)
		return failure, err
	}
	var sequenceTaken *issues.SequenceTakenError
	if errors.As(mutationErr, &sequenceTaken) {
		failure, err := cli.NewFailure(cli.CodeDuplicateEntity, sequenceTaken.Error(), &cli.Subject{Type: cli.SubjectIssue, ID: sequenceTaken.IssueID}, map[string]any{"entity_type": "issue", "identity": map[string]any{"fields": []string{"parent_id", "sequence"}, "values": []string{sequenceTaken.EpicID, strconv.Itoa(sequenceTaken.Sequence)}}})
		failure.NextAction = fmt.Sprintf("retry with --sequence %d", sequenceTaken.NextSequence)
		return failure, err
	}
	var duplicateLabel *issues.DuplicateIssueLabelError
	if errors.As(mutationErr, &duplicateLabel) {
		return cli.NewFailure(cli.CodeDuplicateEntity, "entity already exists", &cli.Subject{Type: cli.SubjectIssue, ID: duplicateLabel.IssueID}, map[string]any{"entity_type": "issue_label", "identity": map[string]any{"fields": []string{"issue_id", "label"}, "values": []string{duplicateLabel.IssueID, duplicateLabel.Label}}})
	}
	var duplicateAC *issues.DuplicateAcceptanceCriterionError
	if errors.As(mutationErr, &duplicateAC) {
		return cli.NewFailure(cli.CodeDuplicateEntity, "entity already exists", &cli.Subject{Type: cli.SubjectIssue, ID: duplicateAC.IssueID}, map[string]any{"entity_type": "acceptance_criterion", "identity": map[string]any{"fields": []string{"issue_id", "ordinal"}, "values": []string{duplicateAC.IssueID, fmt.Sprintf("%d", duplicateAC.Ordinal)}}})
	}
	var limit *issues.ResultLimitExceededError
	if errors.As(mutationErr, &limit) {
		return cli.NewFailure(cli.CodeResultLimitExceeded, "result exceeds its collection limit", nil, map[string]any{"collection": limit.Collection, "limit": limit.Limit, "observed": limit.Observed})
	}
	var unsupportedKind *issues.UnsupportedKindError
	if errors.As(mutationErr, &unsupportedKind) {
		return cli.NewFailure(cli.CodeUnsupportedKind, "issue kind is unsupported", nil, map[string]any{"argument": "kind", "value": unsupportedKind.Kind, "allowed": []string{"epic", "task", "subtask"}})
	}
	var hierarchy *issues.HierarchyInvalidError
	if errors.As(mutationErr, &hierarchy) {
		return cli.NewFailure(cli.CodeHierarchyInvalid, "issue hierarchy is invalid", &cli.Subject{Type: cli.SubjectIssue, ID: issueID}, map[string]any{"kind": hierarchy.Kind, "parent_id": optionalString(hierarchy.ParentID), "parent_kind": optionalString(hierarchy.ParentKind), "rule": hierarchy.Rule})
	}
	var commandTransition *issues.CommandTransitionError
	if errors.As(mutationErr, &commandTransition) {
		failure, err := transitionNotPermittedFailure(commandTransition.IssueID, commandTransition.From, commandTransition.To, []string{commandTransition.Rule})
		failure.Message, failure.NextAction = commandTransition.Message, commandTransition.Next
		return failure, err
	}
	var invalidTransition *issues.InvalidTransitionError
	if errors.As(mutationErr, &invalidTransition) {
		return transitionNotPermittedFailure(invalidTransition.IssueID, invalidTransition.CurrentState, invalidTransition.RequestedState, nil)
	}
	var blockedTransition *issues.BlockedTransitionError
	if errors.As(mutationErr, &blockedTransition) {
		unsatisfied := make([]string, 0, len(blockedTransition.Unmet))
		for _, unmet := range blockedTransition.Unmet {
			unsatisfied = append(unsatisfied, unmet.Rule)
		}
		failure, err := transitionNotPermittedFailure(blockedTransition.IssueID, blockedTransition.CurrentState, blockedTransition.RequestedState, unsatisfied)
		for _, rule := range unsatisfied {
			if rule == "lane-lowering-requires-waiver" {
				failure.NextAction = "after hand-off, lower the gates with fid waive " + blockedTransition.IssueID
			}
		}
		return failure, err
	}
	return genericFailure(mutationErr, cli.CodeInvalidArgument, "invalid Issue mutation request", nil, map[string]any{"argument": "request", "value": nil, "allowed": []string{"accepted " + operation + " input"}})
}

func transitionNotPermittedFailure(issueID, fromState, toState string, unsatisfied []string) (cli.Failure, error) {
	if unsatisfied == nil {
		unsatisfied = []string{}
	}
	return cli.NewFailure(cli.CodeTransitionNotPermitted, "Issue transition is not permitted", &cli.Subject{Type: cli.SubjectIssue, ID: issueID}, map[string]any{"from_state": fromState, "to_state": toState, "unsatisfied": unsatisfied})
}

func optionalString(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func laneLabel(lane string) string { return strings.ToUpper(lane[:1]) + lane[1:] }
