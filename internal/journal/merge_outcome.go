package journal

import (
	"database/sql"
	"fmt"

	"github.com/mbell-nzl/fid/internal/mergerecord"
)

func validateMergeOutcome(tx *sql.Tx, e Event, effect Effect, actor, at string) error {
	if e.CommandName != "merge.finish" || effect.Values["actor"] != actor || effect.Values["at"] != at ||
		!currentKeys(effect.Values, "intent_id outcome merge_commit actor at") {
		return fmt.Errorf("merge outcome differs from Event")
	}
	id, _ := effect.Values["intent_id"].(string)
	outcome, _ := effect.Values["outcome"].(string)
	commit, _ := effect.Values["merge_commit"].(string)
	intent, err := mergerecord.IntentByID(tx, id)
	if err != nil {
		return err
	}
	r := mergerecord.Outcome{ID: e.Aggregate.ID, IntentID: id, Outcome: outcome, MergeCommit: commit, Actor: actor, At: at}
	if err := r.Validate(intent); err != nil {
		return err
	}
	latest, err := mergerecord.LatestOutcome(tx, id)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == nil && (latest.Outcome != mergerecord.Unknown || r.Outcome == mergerecord.Unknown) {
		return fmt.Errorf("merge attempt already has an outcome")
	}
	return nil
}
