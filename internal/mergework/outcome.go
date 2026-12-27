package mergework

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
)

// FinishAutomatic appends the attempt's outcome. An interrupted attempt has
// no outcome yet; an unknown receipt may later gain definitive evidence.
func FinishAutomatic(o Options, intentID, outcome, mergeCommit string) (mergerecord.Outcome, error) {
	var result mergerecord.Outcome
	if !strings.HasPrefix(o.Actor, "agent:") {
		return result, fmt.Errorf("merge attempt ending requires its agent actor")
	}
	err := withWrite(o, func(ctx writeContext) (journal.Event, error) {
		intent, err := mergerecord.IntentByID(ctx.conn, intentID)
		if err != nil {
			return journal.Event{}, err
		}
		existing, err := mergerecord.ReadOutcome(ctx.conn, intentID, outcome)
		if err == nil {
			if err := existing.Validate(intent); err != nil {
				return journal.Event{}, err
			}
			if existing.Actor != o.Actor || existing.MergeCommit != mergeCommit {
				return journal.Event{}, fmt.Errorf("merge outcome retry differs from original")
			}
			result = existing
			return journal.Event{}, nil
		}
		if err != sql.ErrNoRows {
			return journal.Event{}, err
		}
		id, err := ctx.id("AMO", "automatic_merge_outcomes")
		if err != nil {
			return journal.Event{}, err
		}
		result = mergerecord.Outcome{ID: id, IntentID: intentID, Outcome: outcome, MergeCommit: mergeCommit, Actor: o.Actor, At: ctx.at}
		if err := result.Validate(intent); err != nil {
			return journal.Event{}, err
		}
		effect := journal.Effect{Op: "insert", Table: "automatic_merge_outcomes", PK: map[string]any{"id": id}, Values: map[string]any{
			"intent_id": intentID, "outcome": outcome, "merge_commit": mergeCommit, "actor": o.Actor, "at": ctx.at,
		}}
		return journal.Event{EventType: "merge.automatic-finished", CommandName: "merge.finish", Aggregate: journal.Aggregate{ID: id, Type: "merge-outcome"}, Effects: []journal.Effect{effect}}, nil
	})
	if err != nil {
		return result, fmt.Errorf("finish automatic merge: %w", err)
	}
	return result, nil
}
