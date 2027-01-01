package mergework

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergeready"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/persondecision"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// RecordAutomatic rechecks permission under the ledger lock for each new attempt.
// Retrying the same key returns the original receipt, even after an observation.
func RecordAutomatic(o Options, handoff, head, attemptKey string) (mergerecord.Intent, error) {
	var result mergerecord.Intent
	if !strings.HasPrefix(o.Actor, "agent:") || !policy.Allows(o.Actor, policy.WorkSet) {
		return result, fmt.Errorf("automatic merge recording requires an agent work actor")
	}
	if !mergerecord.ValidAttemptKey(attemptKey) {
		return result, fmt.Errorf("invalid merge attempt key")
	}
	err := withWrite(o, func(ctx writeContext) (journal.Event, error) {
		if err := epicrun.RefuseOrdinary(ctx.conn, o.TaskID); err != nil {
			return journal.Event{}, err
		}
		existing, err := mergerecord.IntentByKey(ctx.conn, attemptKey)
		if err == nil {
			if existing.Actor != o.Actor || existing.TaskID != o.TaskID || existing.HandoffID != handoff || existing.Head != head {
				return journal.Event{}, fmt.Errorf("merge attempt retry differs from original")
			}
			result = existing
			return journal.Event{}, nil
		}
		if err != sql.ErrNoRows {
			return journal.Event{}, err
		}
		ready, err := mergeready.Read(o.WorkspaceRoot, ctx.conn, o.TaskID)
		if err != nil {
			return journal.Event{}, err
		}
		h, err := reviewrecord.LatestHandoff(ctx.conn, o.TaskID)
		if err != nil {
			return journal.Event{}, err
		}
		if ready == nil || !ready.Ready || ready.Head != head || h.ID != handoff {
			return journal.Event{}, fmt.Errorf("automatic merge requires merge_readiness for this hand-off and head")
		}
		loaded, err := policy.Load(o.WorkspaceRoot)
		if err != nil {
			return journal.Event{}, err
		}
		fp, err := fingerprint.Compute(o.WorkspaceRoot, h.Base, h.Head)
		if err != nil {
			return journal.Event{}, err
		}
		id, err := ctx.id("AMI", "automatic_merge_intents")
		if err != nil {
			return journal.Event{}, err
		}
		result = mergerecord.Intent{ID: id, AttemptKey: attemptKey, TaskID: o.TaskID, HandoffID: handoff, Head: head, Actor: o.Actor, At: ctx.at, Policy: loaded.Effective, SourceRef: loaded.Source.Ref, DefaultCommit: loaded.Source.Commit, Binding: reviewrecord.Binding{Algorithm: fp.Algorithm, Fingerprint: fp.Fingerprint, Base: fp.Base, Head: fp.Head}}
		raw, err := journal.MarshalCanonicalJSON(result)
		if err != nil {
			return journal.Event{}, err
		}
		return journal.Event{EventType: "merge.automatic-recorded", CommandName: "merge.record", Aggregate: journal.Aggregate{ID: id, Type: "merge-intent"}, Effects: []journal.Effect{{Op: "insert", Table: "automatic_merge_intents", PK: map[string]any{"id": id}, Values: map[string]any{"task_id": o.TaskID, "handoff_id": handoff, "head": head, "record_json": string(raw)}}}}, nil
	})
	if err != nil {
		return result, fmt.Errorf("record automatic merge: %w", err)
	}
	return result, nil
}

// ClearAutomatic records a person's reason and covers all stops through the
// current one. A later red result stops merges again, including after a clear.
func ClearAutomatic(o Options, reason string) (map[string]any, error) {
	if !policy.Allows(o.Actor, policy.PersonDecisions) {
		return nil, &persondecision.DeniedError{Actor: o.Actor}
	}
	if strings.TrimSpace(reason) == "" {
		return nil, &persondecision.ReasonRequiredError{}
	}
	var result map[string]any
	err := withWrite(o, func(ctx writeContext) (journal.Event, error) {
		stop, err := mergerecord.ActiveStop(ctx.conn)
		if err != nil {
			return journal.Event{}, err
		}
		if stop == "" {
			var event journal.Event
			event, result, err = clearEpicCIStop(ctx, o, reason)
			return event, err
		}
		id, err := ctx.id("AMC", "automatic_merge_clears")
		if err != nil {
			return journal.Event{}, err
		}
		result = map[string]any{"id": id, "stop_id": stop, "actor": o.Actor, "reason": reason, "at": ctx.at}
		return journal.Event{EventType: "merge.automatic-cleared", CommandName: "merge.clear", Aggregate: journal.Aggregate{ID: id, Type: "merge-clear"}, Effects: []journal.Effect{{Op: "insert", Table: "automatic_merge_clears", PK: map[string]any{"id": id}, Values: map[string]any{"stop_id": stop, "actor": o.Actor, "reason": reason, "at": ctx.at}}}}, nil
	})
	if err != nil {
		return nil, fmt.Errorf("clear automatic merge stop: %w", err)
	}
	return result, nil
}
