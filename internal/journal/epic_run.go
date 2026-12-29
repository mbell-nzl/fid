package journal

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/policy"
)

func validateEpicRun(tx *sql.Tx, event Event) error {
	command := event.EventType
	if event.EventType == "epic.reapprove" {
		command = "epic.pre-approve"
	}
	if event.CommandName != command || event.Repository != nil || event.Idempotency != nil || len(event.Effects) != 1 {
		return fmt.Errorf("invalid epic run Event envelope")
	}
	e := event.Effects[0]
	if err := validateCurrentEffect(event, e); err != nil {
		return err
	}
	actor := event.ActorV2.ActorType + ":" + event.ActorV2.ActorID
	at := event.OccurredAt.UTC().Format(time.RFC3339)
	if event.EventType == "epic.pre-approve" {
		var run epicrun.Record
		if err := decodeCheckJSON(e.Values["record_json"], &run); err != nil {
			return err
		}
		if run.ID != e.PK["id"] || run.EpicID != e.Values["epic_id"] || run.EpicID != event.Aggregate.ID || run.Actor != actor || run.At != at {
			return fmt.Errorf("pre-approval record differs from Event")
		}
		return epicrun.Admit(tx, run)
	}
	if event.EventType == "epic.reapprove" {
		var a epicrun.Reapproval
		if err := decodeCheckJSON(e.Values["record_json"], &a); err != nil {
			return err
		}
		if a.ID != e.PK["id"] || a.RunID != e.Values["epic_run_id"] || a.EpicID != event.Aggregate.ID || a.Actor != actor || a.At != at {
			return fmt.Errorf("re-approval record differs from Event")
		}
		return epicrun.AdmitReapproval(tx, a)
	}
	var w epicrun.Withdrawal
	if err := decodeCheckJSON(e.Values["record_json"], &w); err != nil {
		return err
	}
	if w.RunID != e.PK["epic_run_id"] || w.EpicID != event.Aggregate.ID || w.Actor != actor || w.At != at || !policy.Allows(actor, policy.PersonDecisions) || strings.TrimSpace(w.Reason) == "" {
		return fmt.Errorf("withdrawal record differs from Event")
	}
	open, err := epicrun.Open(tx)
	if err != nil {
		return err
	}
	if open == nil || open.ID != w.RunID || open.EpicID != w.EpicID {
		return fmt.Errorf("withdrawal requires the open epic run")
	}
	return nil
}
