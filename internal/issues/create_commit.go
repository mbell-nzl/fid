package issues

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/issuestate"
	"github.com/mbell-nzl/fid/internal/journal"
)

type createRequest struct {
	kind, scheduling string
	actor            standaloneActor
	parentID         *string
	specMDPath       *string
	summary          *string
	labels           []string
}

func normalizeCreateRequest(options CreateOptions) (createRequest, error) {
	if strings.TrimSpace(options.WorkspaceRoot) == "" {
		return createRequest{}, fmt.Errorf("create issue: workspace root is required")
	}
	if options.MigrationsFS == nil {
		return createRequest{}, fmt.Errorf("create issue: migrations dir is required")
	}
	if strings.TrimSpace(options.Title) == "" {
		return createRequest{}, fmt.Errorf("create issue: title is required")
	}
	request := createRequest{kind: strings.TrimSpace(options.Kind), scheduling: strings.TrimSpace(options.Scheduling), parentID: trimmedOptionalString(options.ParentID), specMDPath: trimmedOptionalString(options.SpecMDPath)}
	if !supportedIssueKind(request.kind) {
		return createRequest{}, &UnsupportedKindError{Kind: request.kind}
	}
	var err error
	if request.summary, err = normalizeOptionalSummary(options.Summary); err != nil {
		return createRequest{}, fmt.Errorf("create issue: %w", err)
	}
	if request.actor, err = standaloneActorForOptions(options.Actor); err != nil {
		return createRequest{}, err
	}
	if request.labels, err = normalizedLabels(options.Labels); err != nil {
		return createRequest{}, err
	}
	if options.Lane != nil {
		if err := validateLaneChange(issueUpdateState{Kind: request.kind}, options.Lane, options.Actor); err != nil {
			return createRequest{}, err
		}
	}
	return request, validateCreateOptions(request.kind, request.parentID, options.Priority, options.Sequence, request.scheduling)
}

func ensureIssueProjection(options CreateOptions) (config.ProjectConfig, error) {
	if _, err := journal.EnsureProjectionFresh(options.WorkspaceRoot, options.MigrationsFS); err != nil {
		return config.ProjectConfig{}, err
	}
	return config.ReadProjectConfig(filepath.Join(config.LedgerDir(options.WorkspaceRoot), config.ConfigFileName))
}

func commitCreate(options CreateOptions, request createRequest) (CreateResult, error) {
	projectConfig, err := ensureIssueProjection(options)
	if err != nil {
		return CreateResult{}, err
	}
	argv := issueCreateArgv(options, request)
	var result CreateResult
	err = journal.WithLock(options.WorkspaceRoot, journal.LockOwner{Command: strings.Join(argv, " ")}, func(lock *journal.WriteLock) error {
		conn, err := fiddb.Open(filepath.Join(config.LedgerDir(options.WorkspaceRoot), config.DatabaseFileName))
		if err != nil {
			return err
		}
		defer closeIssueDB(conn)
		result, err = createUnderLock(conn, lock, options, request, projectConfig)
		return err
	})
	return result, err
}

func createUnderLock(conn *sql.DB, lock *journal.WriteLock, options CreateOptions, request createRequest, project config.ProjectConfig) (CreateResult, error) {
	issueID, activityID, resolved, err := createIdentifiers(conn, project.IssuePrefix, request)
	if err != nil {
		return CreateResult{}, err
	}
	values, effects := createIssueEffects(options, request, issueID, resolved)
	event, err := prepareCreateEvent(lock, options, request, issueID, activityID, values, effects)
	if err != nil {
		return CreateResult{}, err
	}
	result := CreateResult{Lane: options.Lane, ID: issueID, Kind: request.kind, Title: options.Title, Summary: request.summary, Status: resolved.InitialState, Revision: 1, OccurredAt: event.OccurredAt.UTC().Format(time.RFC3339Nano), IdempotencyKey: options.IdempotencyKey}
	return commitCreateEvent(conn, lock, project.ProjectID, request, options, event, result)
}

func createIdentifiers(conn *sql.DB, prefix string, request createRequest) (string, string, issuestate.ResolvedIssueWorkflow, error) {
	issueID, err := journal.GenerateID(prefix, func(candidate string) (bool, error) { return issueIDExists(conn, candidate) })
	if err != nil {
		return "", "", issuestate.ResolvedIssueWorkflow{}, err
	}
	if err := validateParentConstraint(conn, request.kind, request.parentID); err != nil {
		return "", "", issuestate.ResolvedIssueWorkflow{}, err
	}
	if err := requireExistingLabels(conn, request.labels); err != nil {
		return "", "", issuestate.ResolvedIssueWorkflow{}, err
	}
	activityID, err := nextIssueActivityID(conn)
	if err != nil {
		return "", "", issuestate.ResolvedIssueWorkflow{}, err
	}
	resolved, err := issuestate.ResolveIssueWorkflow(conn, request.kind)
	return issueID, activityID, resolved, err
}

func createIssueEffects(options CreateOptions, request createRequest, issueID string, resolved issuestate.ResolvedIssueWorkflow) (map[string]any, []journal.Effect) {
	timestamp := issueMutationNow(options.Clock).Format(time.RFC3339)
	values := map[string]any{"kind": request.kind, "title": options.Title, "workflow_id": resolved.ID, "status": resolved.InitialState, "revision": 1, "owner_role": defaultIssueOwnerRole(request.kind), "created_at": timestamp, "updated_at": timestamp}
	if request.summary != nil {
		values["summary"] = *request.summary
	}
	if options.Lane != nil {
		values["lane"] = *options.Lane
	}
	if request.parentID != nil {
		values["parent_id"] = *request.parentID
	}
	if options.Priority != nil {
		values["priority"] = *options.Priority
	}
	if options.Sequence != nil {
		values["sequence"] = *options.Sequence
	}
	if request.specMDPath != nil {
		values["spec_md_path"] = *request.specMDPath
	}
	effects := []journal.Effect{{Op: "insert", Table: "issues", PK: map[string]any{"id": issueID}, Values: values}}
	if request.kind == "epic" {
		effects = append(effects, journal.Effect{Op: "insert", Table: "epic_metadata", PK: map[string]any{"issue_id": issueID}, Values: map[string]any{"scheduling": request.scheduling}})
	}
	for _, label := range request.labels {
		effects = append(effects, journal.Effect{Op: "insert", Table: "issue_labels", PK: map[string]any{"issue_id": issueID, "label": label}, Values: map[string]any{}})
	}
	return values, effects
}

func prepareCreateEvent(lock *journal.WriteLock, options CreateOptions, request createRequest, issueID, activityID string, values map[string]any, effects []journal.Effect) (journal.Event, error) {
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "issue.created", OccurredAt: issueMutationNow(options.Clock), ActorV2: request.actor.eventActor(), Aggregate: journal.Aggregate{ID: issueID, Sequence: 1, Type: "issue"}, CommandName: "issue.create", Effects: effects}
	prepared, err := journal.PrepareEvent(lock, event)
	if err != nil {
		return journal.Event{}, err
	}
	timestamp := prepared.OccurredAt.UTC().Format(time.RFC3339)
	values["created_at"], values["updated_at"] = timestamp, timestamp
	event.Effects = append(effects, issueActivityEffect(activityID, prepared.EventID, request.actor.id, timestamp, issueID, "issue-created", map[string]any{"kind": request.kind, "title": options.Title, "parent_id": parentIDValue(request.parentID)}))
	return event, nil
}

func commitCreateEvent(conn *sql.DB, lock *journal.WriteLock, projectID string, request createRequest, options CreateOptions, event journal.Event, result CreateResult) (CreateResult, error) {
	resultJSON, err := createResultJSON(result)
	if err != nil {
		return CreateResult{}, err
	}
	input := map[string]any{"kind": options.Kind, "title": options.Title}
	aliases := map[string]string{"kind": "--kind", "title": "--title", "priority": "--priority", "sequence": "--sequence", "spec_md_path": "--spec-md", "labels": "--label", "scheduling": "--scheduling"}
	if options.Summary != nil {
		input["summary"] = *options.Summary
		aliases["summary"] = "--summary"
	}
	if options.ParentID != nil {
		input["parent_id"] = *options.ParentID
		if options.Kind == "subtask" {
			aliases["parent_id"] = "--parent"
		} else {
			aliases["parent_id"] = "--epic"
		}
	}
	if options.Priority != nil {
		input["priority"] = *options.Priority
	}
	if options.Sequence != nil {
		input["sequence"] = *options.Sequence
	}
	if options.SpecMDPath != nil {
		input["spec_md_path"] = *options.SpecMDPath
	}
	if options.Labels != nil {
		input["labels"] = options.Labels
	}
	if options.Lane != nil {
		input["lane"] = *options.Lane
		aliases["lane"] = "--lane"
	}
	if options.Scheduling != "" {
		input["scheduling"] = options.Scheduling
	}
	digest, fields, err := journal.ComputeRequestDigest(map[string]any{"actor": request.actor, "operation": "issue.create", "project_id": projectID, "request": input}, options.Actor, aliases)
	if err != nil {
		return CreateResult{}, err
	}
	outcome, err := journal.CommitIdempotent(lock, conn, journal.IdempotencyRequest{OperationScope: "issue.create:" + projectID, IdempotencyKey: options.IdempotencyKey, RequestDigest: digest, RequestFieldDigests: fields}, event, func(journal.Event) (journal.IdempotencyMutation, error) {
		// CommitIdempotent replays a prior success before checking occupancy.
		if err := validateCreateSequence(conn, options, request); err != nil {
			return journal.IdempotencyMutation{}, err
		}
		return journal.IdempotencyMutation{EntityID: result.ID, ResultJSON: resultJSON}, nil
	})
	if err != nil {
		return CreateResult{}, err
	}
	return createResultFromJSON(outcome.ResultJSON, outcome.EventID, outcome.Replayed)
}
