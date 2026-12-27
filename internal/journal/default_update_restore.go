package journal

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// PendingAssuredUpdate identifies an interrupted return of the latest
// hand-off. The builder's current reservation must follow the original
// hand-off's hold in the same worktree, without a person taking it over.
type PendingAssuredUpdate struct {
	HandoffID, Tree, PriorHold, ParkedHold, ReworkAt, ParkedAt string
	Revision                                                   int
}

func ReadPendingAssuredUpdate(conn reviewrecord.Queryer, task string) (*PendingAssuredUpdate, error) {
	h, err := reviewrecord.LatestHandoff(conn, task)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var pending PendingAssuredUpdate
	pending.HandoffID, pending.Tree, pending.PriorHold = h.ID, h.Tree, h.HoldID
	err = conn.QueryRow(`WITH RECURSIVE chain(id, previous, worktree, parked) AS (
 SELECT id,replaces_hold_id,worktree_id,id FROM holds
 WHERE task_id=? AND kept=1 AND end_reason='interrupted'
 UNION
 SELECT p.id,p.replaces_hold_id,c.worktree,c.parked FROM chain c
 JOIN holds p ON p.id=c.previous AND p.task_id=? AND p.worktree_id=c.worktree
 WHERE p.end_reason IN ('interrupted','replaced','review')
 )
 SELECT i.revision,c.parked,h.rework_at,parked.ended_at FROM chain c
 JOIN holds parked ON parked.id=c.parked
 JOIN holds h ON h.id=c.id
 JOIN issues i ON i.id=h.task_id
 WHERE h.id=? AND h.kept=0 AND h.end_reason='review' AND h.rework_at IS NOT NULL
 AND i.status='in_progress' AND (i.lane='assured' OR ?='assured')
 AND EXISTS (SELECT 1 FROM default_conflicts d WHERE d.hold_id=h.id AND d.task_id=i.id
   AND json_extract(d.record_json,'$.handoff_id')=?
   AND json_extract(d.record_json,'$.head')=?
   AND json_extract(d.record_json,'$.cause') IN ('default-behind','default-conflict'))
 AND NOT EXISTS (SELECT 1 FROM questions q WHERE q.task_id=i.id AND q.resolved_at IS NULL)
 AND NOT EXISTS (SELECT 1 FROM chain steps JOIN holds step ON step.id=steps.id
   JOIN person_decisions d ON d.kind='takeover' AND d.subject_id=i.id
     AND d.actor=step.actor AND d.decided_at=step.since
   WHERE step.id<>h.id)`,
		task, task, h.HoldID, h.Lane, h.ID, h.Head).Scan(&pending.Revision, &pending.ParkedHold, &pending.ReworkAt, &pending.ParkedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read interrupted Assured default update: %w", err)
	}
	return &pending, nil
}

// RestoreMergedDefaultUpdateEffects returns the original hand-off to review
// after its merge has been observed. The two reservation changes occur in
// order to satisfy the unique open-hold constraints throughout projection.
func RestoreMergedDefaultUpdateEffects(conn reviewrecord.Queryer, task string, at time.Time) ([]Effect, error) {
	pending, err := ReadPendingAssuredUpdate(conn, task)
	if err != nil {
		return nil, err
	}
	if pending == nil {
		return nil, fmt.Errorf("no interrupted Assured default update to restore")
	}
	merge, err := mergerecord.LatestMerge(conn, task)
	if err != nil {
		return nil, err
	}
	stamp := at.UTC().Format(time.RFC3339)
	if merge.TaskID != task || merge.HandoffID != pending.HandoffID || merge.HeadTree != pending.Tree || merge.ObservedAt > stamp || pending.ParkedAt > stamp {
		return nil, fmt.Errorf("restoring the hand-off requires its recorded merge")
	}
	return []Effect{
		{Op: "update", Table: "holds", PK: map[string]any{"id": pending.ParkedHold}, Values: map[string]any{"kept": false}, Preconditions: map[string]any{"kept": true, "end_reason": "interrupted"}},
		{Op: "update", Table: "holds", PK: map[string]any{"id": pending.PriorHold}, Values: map[string]any{"kept": true, "rework_at": nil}, Preconditions: map[string]any{"kept": false, "end_reason": "review", "rework_at": pending.ReworkAt}},
		{Op: "update", Table: "issues", PK: map[string]any{"id": task}, Values: map[string]any{"status": "in_review", "revision": pending.Revision + 1, "updated_at": stamp}, Preconditions: map[string]any{"status": "in_progress", "revision": pending.Revision}},
	}, nil
}

func validateRestoredDefaultUpdate(tx *sql.Tx, event Event) error {
	if event.CommandName != "task.done" || event.Repository != nil || event.Idempotency != nil {
		return fmt.Errorf("restoring an interrupted default update requires done and a recorded merge")
	}
	expected, err := RestoreMergedDefaultUpdateEffects(tx, event.Aggregate.ID, event.OccurredAt)
	if err != nil {
		return err
	}
	if !currentValuesEqual(event.Effects, expected) {
		return fmt.Errorf("restored default update Effects differ from the atomic restoration")
	}
	return nil
}
