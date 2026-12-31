package journal

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/issuestate"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

const EpicMergeAttemptFamily = "epic.task-merge-attempted"
const EpicMergeObservationFamily = issuestate.FamilyEpicMerge

func EpicMergeAttemptEffect(a epicmerge.Attempt) (Effect, error) {
	raw, err := MarshalCanonicalJSON(a)
	if err != nil {
		return Effect{}, err
	}
	var task, handoff any = a.Permit.TaskID, a.Permit.Request.HandoffID
	if a.Permit.CleanUpdate() {
		task, handoff = nil, nil
	}
	return Effect{Op: "insert", Table: "epic_task_merge_attempts", PK: map[string]any{"id": a.ID}, Values: map[string]any{"epic_run_id": a.Permit.Request.Target.RunID, "task_id": task, "handoff_id": handoff, "record_json": string(raw)}}, nil
}

// EpicMergeObservationEffects binds the observation, state and release in one
// event. A mismatch is still retained, but cannot move the task.
func EpicMergeObservationEffects(q reviewrecord.Queryer, a epicmerge.Attempt, o *epicmerge.Observation) ([]Effect, error) {
	if err := o.Validate(a); err != nil {
		return nil, err
	}
	var revision int
	var hold string
	if a.Permit.CleanUpdate() {
		o.InEpic = o.Matches(a)
	} else {
		var err error
		revision, hold, err = epicmerge.Reservation(q, a)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		o.InEpic = err == nil && o.Matches(a)
	}
	raw, err := MarshalCanonicalJSON(o)
	if err != nil {
		return nil, err
	}
	effects := []Effect{{Op: "insert", Table: "epic_task_merge_observations", PK: map[string]any{"id": o.ID}, Values: map[string]any{"attempt_id": a.ID, "record_json": string(raw)}}}
	if o.InEpic && !a.Permit.CleanUpdate() {
		effects = append(effects,
			Effect{Op: "update", Table: "issues", PK: map[string]any{"id": a.Permit.TaskID}, Values: map[string]any{"status": "in_epic", "revision": revision + 1, "updated_at": o.At}, Preconditions: map[string]any{"status": "in_review", "revision": revision}},
			Effect{Op: "update", Table: "holds", PK: map[string]any{"id": hold}, Values: map[string]any{"kept": false}, Preconditions: map[string]any{"kept": true}})
	}
	return effects, nil
}

func validateEpicTaskMerge(tx *sql.Tx, event Event) error {
	if event.CommandName != event.EventType || event.Idempotency != nil || event.Repository != nil || event.Aggregate.Sequence != 1 || len(event.Effects) == 0 {
		return fmt.Errorf("invalid epic task merge event envelope")
	}
	actor := event.ActorV2.ActorType + ":" + event.ActorV2.ActorID
	at := event.OccurredAt.UTC().Format(time.RFC3339)
	first := event.Effects[0]
	if err := validateCurrentEffect(event, first); err != nil {
		return err
	}
	if event.EventType == EpicMergeAttemptFamily {
		var a epicmerge.Attempt
		if err := decodeCheckJSON(first.Values["record_json"], &a); err != nil {
			return err
		}
		expected, err := EpicMergeAttemptEffect(a)
		if err != nil {
			return err
		}
		if len(event.Effects) != 1 || a.ID != event.Aggregate.ID || first.PK["id"] != a.ID || first.Values["epic_run_id"] != a.Permit.Request.Target.RunID || !matchingMergeFields(first.Values, expected.Values) || actor != a.Permit.Actor || at != a.At {
			return fmt.Errorf("epic merge attempt differs from event")
		}
		return epicmerge.AdmitAttempt(tx, a)
	}
	return validateEpicTaskObservation(tx, event, actor, at)
}

func validateEpicTaskObservation(tx *sql.Tx, event Event, actor, at string) error {
	first := event.Effects[0]
	var o epicmerge.Observation
	fields, err := decodeCurrentJSON(first.Values["record_json"].(string))
	if err != nil {
		return err
	}
	object, ok := fields.(map[string]any)
	if !ok || !currentKeys(object, "id attempt_id actor at pr repository state branch head commit target_tip cross_repository merged_at in_epic") {
		return fmt.Errorf("epic merge observation requires all recorded facts")
	}
	if _, ok := object["cross_repository"].(bool); !ok {
		return fmt.Errorf("epic merge observation requires repository scope")
	}
	if _, ok := object["in_epic"].(bool); !ok {
		return fmt.Errorf("epic merge observation requires its counted state")
	}
	if err := decodeCheckJSON(first.Values["record_json"], &o); err != nil {
		return err
	}
	if o.ID != event.Aggregate.ID || first.PK["id"] != o.ID || first.Values["attempt_id"] != o.AttemptID || o.Actor != actor || o.At != at {
		return fmt.Errorf("epic merge observation differs from event")
	}
	a, err := epicmerge.ReadAttempt(tx, o.AttemptID)
	if err != nil {
		return err
	}
	if _, err := epicmerge.ReadObservation(tx, a.ID); err != sql.ErrNoRows {
		if err != nil {
			return err
		}
		return fmt.Errorf("epic merge attempt already observed")
	}
	counted := o.InEpic
	expected, err := EpicMergeObservationEffects(tx, a, &o)
	if err != nil {
		return err
	}
	if counted != o.InEpic || len(expected) != len(event.Effects) {
		return fmt.Errorf("epic merge observation must move and release only its verified task")
	}
	for i, want := range expected[1:] {
		actual := event.Effects[i+1]
		if actual.Table != want.Table || actual.Op != want.Op || len(actual.Prior) != 0 || !matchingMergeFields(actual.PK, want.PK) || !matchingMergeFields(actual.Values, want.Values) || !matchingMergeFields(actual.Preconditions, want.Preconditions) {
			return fmt.Errorf("epic merge observation changes the wrong task or reservation")
		}
	}
	return nil
}

func matchingMergeFields(actual, want map[string]any) bool {
	if len(actual) != len(want) {
		return false
	}
	for k, v := range want {
		if !currentValuesEqual(actual[k], v) {
			return false
		}
	}
	return true
}
