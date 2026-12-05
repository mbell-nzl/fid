package issues

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/policysnapshot"
)

type MoveOptions struct {
	WorkspaceRoot                                 string
	MigrationsFS                                  fs.FS
	TaskID, EpicID, Actor, Reason, IdempotencyKey string
	Sequence                                      *int
}

type MoveResult struct {
	journal.IssueMove
	Replayed   bool   `json:"replayed"`
	OccurredAt string `json:"event_occurred_at"`
	EventID    string `json:"-"`
}

// Move changes only the task's epic and scheduling position. Its subtasks and
// dependency links continue to refer to the same task identity.
func Move(o MoveOptions) (MoveResult, error) {
	actor, err := standaloneActorForOptions(o.Actor)
	if err != nil {
		return MoveResult{}, err
	}
	var result MoveResult
	err = journal.WithLock(o.WorkspaceRoot, journal.LockOwner{Command: "fid issue move " + o.TaskID}, func(lock *journal.WriteLock) error {
		if _, err := journal.EnsureProjectionFreshWithLock(lock, o.MigrationsFS); err != nil {
			return err
		}
		conn, err := fiddb.Open(filepath.Join(config.LedgerDir(o.WorkspaceRoot), config.DatabaseFileName))
		if err != nil {
			return err
		}
		defer closeIssueDB(conn)
		request, err := moveRequest(o)
		if err != nil {
			return err
		}
		if o.IdempotencyKey != "" {
			outcome, found, err := journal.ReplayIdempotent(conn, request)
			if err != nil {
				return err
			}
			if found {
				result, err = decodeMove(outcome.ResultJSON, outcome.EventID, true)
				return err
			}
		}
		loaded, err := policy.Load(o.WorkspaceRoot)
		if err != nil {
			return err
		}
		state, err := journal.ResolveIssueMove(conn, o.TaskID, o.EpicID, o.Actor, o.Reason, o.Sequence, loaded.Effective.Orchestrators)
		if err != nil {
			return err
		}
		now := time.Now().UTC().Truncate(time.Second)
		if err := policysnapshot.Ensure(lock, conn, loaded, now); err != nil {
			return err
		}
		event, err := moveEvent(o.WorkspaceRoot, conn, lock, actor, state, now)
		if err != nil {
			return err
		}
		result = MoveResult{IssueMove: state.IssueMove, OccurredAt: now.Format(time.RFC3339)}
		if o.IdempotencyKey == "" {
			event, err = journal.CommitEvent(lock, conn, event)
			result.EventID = event.EventID
			return err
		}
		raw, err := journal.MarshalCanonicalJSON(result)
		if err != nil {
			return err
		}
		outcome, err := journal.CommitIdempotent(lock, conn, request, event, func(journal.Event) (journal.IdempotencyMutation, error) {
			return journal.IdempotencyMutation{EntityID: o.TaskID, ResultJSON: string(raw)}, nil
		})
		if err != nil {
			return err
		}
		result, err = decodeMove(outcome.ResultJSON, outcome.EventID, outcome.Replayed)
		return err
	})
	return result, err
}

func moveRequest(o MoveOptions) (journal.IdempotencyRequest, error) {
	cfg, err := config.ReadProjectConfig(filepath.Join(config.LedgerDir(o.WorkspaceRoot), config.ConfigFileName))
	if err != nil {
		return journal.IdempotencyRequest{}, err
	}
	request := map[string]any{"task": o.TaskID, "epic": o.EpicID, "reason": o.Reason}
	if o.Sequence != nil {
		request["sequence"] = *o.Sequence
	}
	digest, fields, err := journal.ComputeRequestDigest(map[string]any{"actor": o.Actor, "operation": "issue.move", "project_id": cfg.ProjectID, "request": request}, o.Actor, map[string]string{"task": "task", "epic": "--epic", "reason": "--reason", "sequence": "--sequence"})
	return journal.IdempotencyRequest{OperationScope: "issue.move:" + cfg.ProjectID, IdempotencyKey: o.IdempotencyKey, RequestDigest: digest, RequestFieldDigests: fields}, err
}

func moveEvent(root string, conn *sql.DB, lock *journal.WriteLock, actor standaloneActor, s journal.IssueMoveState, now time.Time) (journal.Event, error) {
	sequence, err := journal.NextAggregateSequence(filepath.Join(config.LedgerDir(root), "journal"), journal.Aggregate{ID: s.TaskID, Type: "issue"})
	if err != nil {
		return journal.Event{}, err
	}
	stamp := now.Format(time.RFC3339)
	prior := map[string]any{"parent_id": s.FromEpic, "sequence": moveSequenceValue(s.PriorSequence), "updated_at": s.UpdatedAt}
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "issue.moved", CommandName: "issue.move", OccurredAt: now, ActorV2: actor.eventActor(), Aggregate: journal.Aggregate{Type: "issue", ID: s.TaskID, Sequence: sequence}, Effects: []journal.Effect{{Op: "update", Table: "issues", PK: map[string]any{"id": s.TaskID}, Values: map[string]any{"parent_id": s.ToEpic, "sequence": moveSequenceValue(s.Sequence), "updated_at": stamp}, Prior: prior, Preconditions: prior}}}
	revisions, err := BuildIssueRevisionEffects([]IssueRevision{{IssueID: s.TaskID, Observed: s.Revision}})
	if err != nil {
		return journal.Event{}, err
	}
	event.Effects = append(event.Effects, revisions...)
	event, err = journal.PrepareEvent(lock, event)
	if err != nil {
		return journal.Event{}, err
	}
	activityID, err := nextIssueActivityID(conn)
	if err != nil {
		return journal.Event{}, err
	}
	raw, err := journal.MarshalCanonicalJSON(s.IssueMove)
	if err != nil {
		return journal.Event{}, err
	}
	var details map[string]any
	if err := json.Unmarshal(raw, &details); err != nil {
		return journal.Event{}, fmt.Errorf("encode move details: %w", err)
	}
	event.Effects = append(event.Effects, issueActivityEffect(activityID, event.EventID, s.Actor, stamp, s.TaskID, "issue-moved", details))
	return event, nil
}

func decodeMove(raw, eventID string, replayed bool) (MoveResult, error) {
	var r MoveResult
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return r, fmt.Errorf("decode move result: %w", err)
	}
	r.EventID, r.Replayed = eventID, replayed
	return r, nil
}

func moveSequenceValue(sequence *int) any {
	if sequence == nil {
		return nil
	}
	return *sequence
}
