package journal

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// CIReturnRefusal is an unmet prerequisite for returning a task, as opposed
// to a failure reading the projection.
type CIReturnRefusal struct{ Reason string }

func (r *CIReturnRefusal) Error() string { return r.Reason }

// CIFailureTarget reads the current reservation under the writer's lock (or
// replay transaction). It has no dependence on the GitHub API or git objects.
func CIFailureTarget(conn reviewrecord.Queryer, task string, f mergerecord.CIFailure, at time.Time) (state, hold string, err error) {
	var kind string
	if err := conn.QueryRow(`SELECT kind,status FROM issues WHERE id=?`, task).Scan(&kind, &state); err != nil {
		return state, "", err
	}
	if kind != "task" {
		return state, "", &CIReturnRefusal{"CI return requires a task"}
	}
	h, err := reviewrecord.LatestHandoff(conn, task)
	if errors.Is(err, sql.ErrNoRows) {
		return state, "", &CIReturnRefusal{"CI return requires a hand-off"}
	}
	if err != nil {
		return state, "", err
	}
	if err := f.Validate(h); err != nil {
		return state, "", &CIReturnRefusal{err.Error()}
	}
	kept, err := returnableHandoff(conn, h, at)
	if err != nil {
		return state, "", err
	}
	if err := requireRecordedRunHandoff(conn, h); err != nil {
		return state, "", &CIReturnRefusal{err.Error()}
	}
	if state == "in_review" && kept {
		hold = h.HoldID
	}
	return state, hold, nil
}

// returnableHandoff checks the shared exclusions for returning handed-off
// work. An outstanding merge request may already have landed.
func returnableHandoff(conn reviewrecord.Queryer, h handoffrecord.Record, at time.Time) (bool, error) {
	var merged, reviewing, kept int
	stamp := at.UTC().Format(time.RFC3339)
	if err := conn.QueryRow(`SELECT
 (SELECT count(*) FROM merge_observations WHERE task_id=?),
 (SELECT count(*) FROM review_claims WHERE task_id=? AND handoff_id=? AND ended_at IS NULL AND expires_at>?),
 (SELECT count(*) FROM holds WHERE id=? AND task_id=? AND kept=1 AND end_reason='review' AND ended_at IS NOT NULL AND rework_at IS NULL)`,
		h.TaskID, h.TaskID, h.ID, stamp, h.HoldID, h.TaskID).Scan(&merged, &reviewing, &kept); err != nil {
		return false, err
	}
	if merged != 0 {
		return false, &CIReturnRefusal{"a merge is already recorded"}
	}
	// An unresolved automatic merge request might already have landed.
	var attempts int
	if err := conn.QueryRow(`SELECT count(*) FROM automatic_merge_intents i WHERE i.task_id=?
 AND ((json_extract(i.record_json,'$.attempt_key') IS NOT NULL AND NOT EXISTS
 (SELECT 1 FROM automatic_merge_outcomes o WHERE o.intent_id=i.id AND o.outcome='refused'))
 OR EXISTS (SELECT 1 FROM automatic_merge_outcomes o WHERE o.intent_id=i.id AND o.outcome='merged'))`, h.TaskID).Scan(&attempts); err != nil {
		return false, err
	}
	if attempts != 0 {
		return false, &CIReturnRefusal{"an automatic merge may already have landed"}
	}
	attempt, err := epicrecord.UnreconciledMergeAttempt(conn, h.TaskID, "", "")
	if err != nil {
		return false, err
	}
	if attempt != "" {
		return false, &CIReturnRefusal{fmt.Sprintf("epic merge attempt %s requires reconciliation", attempt)}
	}
	if reviewing != 0 {
		return false, &CIReturnRefusal{"a review is under way"}
	}
	return kept == 1, nil
}

// CIReturnEffects records the observation and returns the builder's
// reservation in one event. The caller must have verified the target.
func CIReturnEffects(conn reviewrecord.Queryer, hold string, record mergerecord.CIReturn, at time.Time) ([]Effect, error) {
	raw, err := MarshalCanonicalJSON(record)
	if err != nil {
		return nil, err
	}
	effects, err := returnReworkEffects(conn, record.TaskID, hold, at)
	if err != nil {
		return nil, err
	}
	insert := Effect{Op: "insert", Table: "ci_rework_returns", PK: map[string]any{"id": record.ID}, Values: map[string]any{"task_id": record.TaskID, "handoff_id": record.HandoffID, "hold_id": hold, "record_json": string(raw)}}
	return append([]Effect{insert}, effects...), nil
}

func validateCIReturn(tx *sql.Tx, event Event) error {
	if event.CommandName != "rework.ci-failure" || event.Aggregate.Sequence != 1 || event.Repository != nil || event.Idempotency != nil || len(event.Effects) != 3 {
		return fmt.Errorf("CI return requires three atomic Effects")
	}
	var r mergerecord.CIReturn
	if err := decodeCheckJSON(event.Effects[0].Values["record_json"], &r); err != nil {
		return err
	}
	if r.ID != event.Aggregate.ID || r.At != event.OccurredAt.UTC().Format(time.RFC3339) || r.Actor != event.ActorV2.ActorType+":"+event.ActorV2.ActorID {
		return fmt.Errorf("CI return differs from event identity, actor or time")
	}
	h, err := reviewrecord.LatestHandoff(tx, r.TaskID)
	if err != nil {
		return err
	}
	if err := r.Validate(h); err != nil {
		return err
	}
	state, hold, err := CIFailureTarget(tx, r.TaskID, r.CIFailure, event.OccurredAt)
	if err != nil {
		return err
	}
	if state != "in_review" || hold == "" {
		return fmt.Errorf("CI return requires the kept hand-off reservation in review")
	}
	if id, err := mergerecord.ExistingCIReturn(tx, r.TaskID, r.CIFailure); err != nil || id != "" {
		if err != nil {
			return err
		}
		return fmt.Errorf("CI failure was already returned")
	}
	expected, err := CIReturnEffects(tx, hold, r, event.OccurredAt)
	if err != nil {
		return err
	}
	if !currentValuesEqual(event.Effects, expected) {
		return fmt.Errorf("CI return Effects differ from the atomic return")
	}
	return nil
}
