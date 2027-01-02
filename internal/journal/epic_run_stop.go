package journal

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epicrun"
)

func validateEpicRunStop(tx *sql.Tx, event Event) error {
	if event.Repository != nil || event.Idempotency != nil || event.Aggregate.Sequence != 1 || len(event.Effects) != 1 {
		return fmt.Errorf("invalid epic run stop event")
	}
	e := event.Effects[0]
	if err := validateCurrentEffect(event, e); err != nil {
		return err
	}
	open, err := epicrun.Open(tx)
	if err != nil {
		return err
	}
	if open == nil {
		return fmt.Errorf("epic stop requires an open run")
	}
	actor, at := event.ActorV2.ActorType+":"+event.ActorV2.ActorID, event.OccurredAt.UTC().Format(time.RFC3339)
	if event.EventType == "epic.run-stop-cleared" {
		active, err := epicrun.ActiveObservedStopOfKind(tx, open.ID, epicrun.MainCIRed)
		if err != nil {
			return err
		}
		reason, _ := e.Values["reason"].(string)
		if event.CommandName != "merge.clear" || active == nil || active.Kind != epicrun.MainCIRed || event.Aggregate.ID != e.PK["id"] || e.Values["stop_id"] != active.ID || e.Values["actor"] != actor || e.Values["at"] != at || strings.TrimSpace(reason) == "" || !currentKeys(e.Values, "stop_id actor reason at") {
			return fmt.Errorf("clear requires the active epic default CI stop and a person's reason")
		}
		return nil
	}
	var stop epicrun.ObservedStop
	if err := decodeCheckJSON(e.Values["record_json"], &stop); err != nil {
		return err
	}
	active, err := epicrun.ActiveObservedStopOfKind(tx, open.ID, stop.Kind)
	if err != nil {
		return err
	}
	if event.CommandName != "merge.epic-verify" && event.CommandName != "merge.epic-record" && event.CommandName != "merge.epic-update" && event.CommandName != "merge.epic-landing" || active != nil || event.Aggregate.ID != stop.ID || e.PK["id"] != stop.ID || e.Values["epic_run_id"] != stop.RunID || stop.Actor != actor || stop.At != at || !currentKeys(e.Values, "epic_run_id record_json") {
		return fmt.Errorf("epic stop differs from event or run already has a stop of this kind")
	}
	if stop.Kind == epicrun.RestrictedUpdate && event.CommandName != "merge.epic-update" {
		return fmt.Errorf("restricted update stop requires an epic update inspection")
	}
	history, err := epicrun.ReadReapprovals(tx, open.ID)
	if err != nil {
		return err
	}
	return stop.Validate(*open, history)
}
