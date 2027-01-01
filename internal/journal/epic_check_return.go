package journal

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func EpicCheckReturnEvent(q reviewrecord.Queryer, h handoffrecord.Record, r epicrun.CheckPathReturn, actor string, at time.Time) (Event, error) {
	effects, err := returnReworkEffects(q, h.TaskID, h.HoldID, at)
	if err != nil {
		return Event{}, err
	}
	raw, err := MarshalCanonicalJSON(r)
	if err != nil {
		return Event{}, err
	}
	insert := Effect{Op: "insert", Table: "epic_check_path_returns", PK: map[string]any{"handoff_id": h.ID}, Values: map[string]any{"task_id": r.TaskID, "epic_run_id": r.Target.RunID, "record_json": string(raw)}}
	kind, name, _ := strings.Cut(actor, ":")
	return Event{EventSchema: EventSchemaV2, EventType: "task.epic-check-returned", CommandName: "next.claim", OccurredAt: at, ActorV2: EventActor{ActorType: kind, ActorID: name, Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"}, Aggregate: Aggregate{ID: h.ID, Type: "epic-check-return", Sequence: 1}, Effects: append([]Effect{insert}, effects...)}, nil
}

func validateEpicCheckReturn(tx *sql.Tx, event Event) error {
	if event.CommandName != "next.claim" || event.Aggregate.Sequence != 1 || event.Repository != nil || event.Idempotency != nil || len(event.Effects) != 3 {
		return fmt.Errorf("check path return requires next.claim and the atomic reservation return")
	}
	insert := event.Effects[0]
	if err := validateCurrentEffect(event, insert); err != nil {
		return err
	}
	var r epicrun.CheckPathReturn
	if err := decodeCheckJSON(insert.Values["record_json"], &r); err != nil {
		return err
	}
	h, err := reviewrecord.LatestHandoff(tx, r.TaskID)
	if err != nil {
		return err
	}
	if event.Aggregate.ID != h.ID || insert.PK["handoff_id"] != h.ID || insert.Values["task_id"] != r.TaskID || insert.Values["epic_run_id"] != r.Target.RunID {
		return fmt.Errorf("check path return differs from event")
	}
	run, err := epicrun.ValidateTaskTarget(tx, r.TaskID, h.Target)
	if err != nil {
		return err
	}
	if run == nil {
		return fmt.Errorf("check path return requires a run task")
	}
	if err := epicrun.ValidateCheckPathReturn(tx, *run, h, r); err != nil {
		return err
	}
	available, err := ReviewReturnAvailable(tx, h, event.OccurredAt)
	if err != nil {
		return err
	}
	if !available {
		return fmt.Errorf("check path return requires the kept hand-off with no review or merge under way")
	}
	expected, err := returnReworkEffects(tx, h.TaskID, h.HoldID, event.OccurredAt)
	if err != nil {
		return err
	}
	if !currentValuesEqual(event.Effects[1:], expected) {
		return fmt.Errorf("check path return changes the wrong reservation")
	}
	return nil
}
