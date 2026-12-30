package journal

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/policy"
)

// IssueMove is the durable attribution and result of moving one task.
type IssueMove struct {
	TaskID   string `json:"task_id"`
	FromEpic string `json:"from_epic"`
	ToEpic   string `json:"to_epic"`
	Sequence *int   `json:"sequence"`
	Actor    string `json:"actor"`
	Reason   string `json:"reason"`
}

type issueMoveRetry struct {
	IssueMove
	Replayed   bool   `json:"replayed"`
	OccurredAt string `json:"event_occurred_at"`
}

type IssueMoveState struct {
	IssueMove
	Revision      int
	PriorSequence *int
	UpdatedAt     any
}

type IssueMoveQuery interface{ QueryRow(string, ...any) *sql.Row }

// IssueMoveError preserves the authority refusal through live admission.
type IssueMoveError struct {
	Authority bool
	Rule      string
}

func (err *IssueMoveError) Error() string { return "issue move: " + err.Rule }

func moveRefusal(rule string) error { return &IssueMoveError{Rule: rule} }
func moveDenied(rule string) error  { return &IssueMoveError{Authority: true, Rule: rule} }

// ResolveIssueMove is shared by the command and admission. It reads only the
// projection and recorded policy, so replay and import need no git or network.
func ResolveIssueMove(q IssueMoveQuery, task, target, actor, reason string, sequence *int, orchestrators []string) (IssueMoveState, error) {
	s := IssueMoveState{IssueMove: IssueMove{TaskID: task, ToEpic: target, Actor: actor, Reason: reason}}
	if !policy.Allows(actor, policy.WorkSet) {
		return s, moveDenied("only people and named agent orchestrators may move tasks")
	}
	if strings.HasPrefix(actor, "agent:") && !slices.Contains(orchestrators, actor) {
		return s, moveDenied("actor is not listed in actors.orchestrators")
	}
	if strings.TrimSpace(reason) == "" {
		return s, moveRefusal("reason is required")
	}
	var kind, status string
	var parent sql.NullString
	var prior sql.NullInt64
	if err := q.QueryRow(`SELECT kind,status,parent_id,sequence,revision,updated_at FROM issues WHERE id=?`, task).Scan(&kind, &status, &parent, &prior, &s.Revision, &s.UpdatedAt); err != nil {
		return s, fmt.Errorf("read move task %s: %w", task, err)
	}
	// Guards use the same timestamp representation as the projector, including
	// its date form at midnight and nullable historical values.
	s.UpdatedAt = normalizeValue(s.UpdatedAt)
	if kind != "task" {
		return s, moveRefusal("only a task can move; subtasks move with their parent")
	}
	if status == "in_epic" {
		return s, moveRefusal("work merged into an epic cannot move; send the epic back for a fix or refuse it")
	}
	if status == "done" || status == "cancelled" {
		return s, moveRefusal("done or cancelled tasks cannot move")
	}
	attempt, err := epicrecord.UnreconciledMergeAttempt(q, task, "", "")
	if err != nil {
		return s, err
	}
	if attempt != "" {
		return s, moveRefusal("epic merge attempt " + attempt + " requires reconciliation before moving the task")
	}
	if !parent.Valid {
		return s, moveRefusal("task must belong to a source epic")
	}
	s.FromEpic = parent.String
	if prior.Valid {
		n := int(prior.Int64)
		s.PriorSequence = &n
	}
	if s.FromEpic == target {
		return s, moveRefusal("target epic is the task's current epic")
	}
	for _, id := range []string{s.FromEpic, target} {
		if err := q.QueryRow(`SELECT kind,status FROM issues WHERE id=?`, id).Scan(&kind, &status); err != nil {
			return s, fmt.Errorf("read move epic %s: %w", id, err)
		}
		if kind != "epic" || status == "done" || status == "cancelled" {
			return s, moveRefusal("source and target must be open epics: " + id)
		}
	}
	if strings.HasPrefix(actor, "agent:") {
		if err := validateOrchestratorMove(q, s); err != nil {
			return s, err
		}
	}
	var scheduling string
	if err := q.QueryRow(`SELECT scheduling FROM epic_metadata WHERE issue_id=?`, target).Scan(&scheduling); err != nil {
		return s, fmt.Errorf("read target scheduling: %w", err)
	}
	if scheduling == "sequential" {
		if sequence == nil {
			var n int
			if err := q.QueryRow(`SELECT coalesce(max(sequence),0)+1 FROM issues WHERE parent_id=?`, target).Scan(&n); err != nil {
				return s, fmt.Errorf("allocate move sequence: %w", err)
			}
			sequence = &n
		}
		if *sequence <= 0 {
			return s, moveRefusal("sequence must be positive")
		}
		var holder string
		err := q.QueryRow(`SELECT id FROM issues WHERE parent_id=? AND sequence=?`, target, *sequence).Scan(&holder)
		if err == nil {
			return s, moveRefusal(fmt.Sprintf("sequence %d is already held by %s", *sequence, holder))
		}
		if err != sql.ErrNoRows {
			return s, err
		}
		s.Sequence = sequence
	} else if sequence != nil {
		return s, moveRefusal("sequence is only valid for a sequential target epic")
	}
	return s, nil
}

func validateOrchestratorMove(q IssueMoveQuery, s IssueMoveState) error {
	var accepted, started, sourceApproved, targetApproved bool
	err := q.QueryRow(`SELECT
 EXISTS(SELECT 1 FROM person_decisions WHERE kind='accept' AND subject_id=?) OR EXISTS(SELECT 1 FROM epic_plan_acceptances WHERE issue_id=?) OR EXISTS(SELECT 1 FROM issue_creators WHERE issue_id=? AND actor LIKE 'human:%'),
 EXISTS(SELECT 1 FROM holds WHERE task_id=?) OR EXISTS(SELECT 1 FROM issues WHERE id=? AND status<>'todo'),
 EXISTS(SELECT 1 FROM person_decisions WHERE kind='approve-epic' AND subject_id=?),
 EXISTS(SELECT 1 FROM person_decisions WHERE kind='approve-epic' AND subject_id=?)`, s.TaskID, s.TaskID, s.TaskID, s.TaskID, s.TaskID, s.FromEpic, s.ToEpic).Scan(&accepted, &started, &sourceApproved, &targetApproved)
	if err != nil {
		return fmt.Errorf("read move authority: %w", err)
	}
	for _, r := range []struct {
		denied bool
		rule   string
	}{{accepted, "task has already been accepted"}, {started, "task has a hold or has already started"}, {sourceApproved, "source epic has a current or stale plan approval"}, {targetApproved, "target epic has a current or stale plan approval"}} {
		if r.denied {
			return moveDenied(r.rule)
		}
	}
	return nil
}

func validateIssueMove(tx *sql.Tx, event Event) error {
	if event.CommandName != "issue.move" || len(event.Effects) < 3 || len(event.Effects) > 4 {
		return moveRefusal("move requires its command, two Issue updates, activity and optional retry")
	}
	scalar, revision, activity := event.Effects[0], event.Effects[1], event.Effects[2]
	if !currentKeys(scalar.Values, "parent_id sequence updated_at") || !currentKeys(scalar.Preconditions, "parent_id sequence updated_at") || !currentKeys(scalar.Prior, "parent_id sequence updated_at") {
		return moveRefusal("move requires guarded parent, sequence and timestamp")
	}
	var recorded IssueMove
	raw, err := json.Marshal(activity.Values["details"])
	if err != nil {
		return err
	}
	// Projection encodes details as JSON text; writers can pass a structured value.
	if text, ok := activity.Values["details"].(string); ok {
		raw = []byte(text)
	}
	if err := unmarshalCurrentJSON(string(raw), &recorded); err != nil {
		return err
	}
	var orchestrators []string
	if event.ActorV2.ActorType == "agent" {
		var raw string
		if err := tx.QueryRow(`SELECT effective_json FROM policy_snapshots ORDER BY sequence DESC LIMIT 1`).Scan(&raw); err != nil {
			return moveDenied("move requires a recorded orchestrator policy")
		}
		var effective policy.Effective
		if err := json.Unmarshal([]byte(raw), &effective); err != nil {
			return err
		}
		orchestrators = effective.Orchestrators
	}
	actor := event.ActorV2.ActorType + ":" + event.ActorV2.ActorID
	state, err := ResolveIssueMove(tx, event.Aggregate.ID, recorded.ToEpic, actor, recorded.Reason, recorded.Sequence, orchestrators)
	if err != nil {
		return err
	}
	if !currentValuesEqual(recorded, state.IssueMove) || activity.Values["event"] != "issue-moved" || activity.Values["actor"] != actor || activity.Values["occurred_at"] != event.OccurredAt.UTC().Format(time.RFC3339) {
		return moveRefusal("move activity must record both epics, sequence, actor and reason")
	}
	wantPrior := map[string]any{"parent_id": state.FromEpic, "sequence": state.PriorSequence, "updated_at": state.UpdatedAt}
	wantValues := map[string]any{"parent_id": state.ToEpic, "sequence": state.Sequence, "updated_at": activity.Values["occurred_at"]}
	if !currentValuesEqual(scalar.Values, wantValues) || !currentValuesEqual(scalar.Prior, wantPrior) || !currentValuesEqual(scalar.Preconditions, wantPrior) || !currentValuesEqual(revision.Preconditions["revision"], state.Revision) {
		return moveRefusal("move Effects differ from the task and recorded move")
	}
	if event.Idempotency != nil {
		if err := validateCurrentIdempotency(event); err != nil {
			return err
		}
		var stored issueMoveRetry
		raw, _ := event.Effects[3].Values["result_json"].(string)
		if err := unmarshalCurrentJSON(raw, &stored); err != nil {
			return err
		}
		if !currentValuesEqual(stored.IssueMove, recorded) || stored.Replayed || stored.OccurredAt != event.OccurredAt.UTC().Format(time.RFC3339) {
			return moveRefusal("move retry result differs from the Event")
		}
	}
	return nil
}
