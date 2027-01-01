package epicmerge

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func ReadAttempt(q reviewrecord.Queryer, id string) (Attempt, error) {
	var a Attempt
	var raw string
	if err := q.QueryRow(`SELECT record_json FROM epic_task_merge_attempts WHERE id=?`, id).Scan(&raw); err != nil {
		return a, err
	}
	err := json.Unmarshal([]byte(raw), &a)
	return a, err
}

// ReadObservation returns sql.ErrNoRows while GitHub's outcome is unknown.
func ReadObservation(q reviewrecord.Queryer, attempt string) (Observation, error) {
	var o Observation
	var raw string
	if err := q.QueryRow(`SELECT record_json FROM epic_task_merge_observations WHERE attempt_id=?`, attempt).Scan(&raw); err != nil {
		return o, err
	}
	err := json.Unmarshal([]byte(raw), &o)
	return o, err
}

type Receipt struct {
	Attempt     Attempt      `json:"attempt"`
	Observation *Observation `json:"observation"`
}

// Summary describes the last recorded outcome of an attempt for people.
func (r Receipt) Summary() string {
	if r.Observation == nil {
		return "awaiting GitHub observation"
	}
	if r.Observation.State == "CLOSED" {
		return "PR closed without merging"
	}
	outcome := "merge " + r.Observation.Commit.SHA
	if !r.Observation.InEpic {
		outcome += " requires reconciliation"
	}
	return outcome
}

// TaskReceipt is a read-only view of the latest attempt for a task.
func TaskReceipt(q reviewrecord.Queryer, task string) (*Receipt, error) {
	var id string
	err := q.QueryRow(`SELECT id FROM epic_task_merge_attempts WHERE task_id=? ORDER BY rowid DESC LIMIT 1`, task).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return receipt(q, id)
}

func receipt(q reviewrecord.Queryer, id string) (*Receipt, error) {
	a, err := ReadAttempt(q, id)
	if err != nil {
		return nil, err
	}
	r := &Receipt{Attempt: a}
	o, err := ReadObservation(q, id)
	if err == nil {
		r.Observation = &o
	} else if err != sql.ErrNoRows {
		return nil, err
	}
	return r, nil
}

// RunReceipts lists attempts in recorded order for withdrawal and recovery.
func RunReceipts(q reviewrecord.Queryer, run string) ([]Receipt, error) {
	rows, err := q.Query(`SELECT id FROM epic_task_merge_attempts WHERE epic_run_id=? ORDER BY rowid`, run)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	receipts := []Receipt{}
	for _, id := range ids {
		r, err := receipt(q, id)
		if err != nil {
			return nil, err
		}
		receipts = append(receipts, *r)
	}
	return receipts, nil
}

// RequireNoAttempt refuses a second send for this task, or a send while
// another attempt in the run has no verified observation.
func RequireNoAttempt(q reviewrecord.Queryer, run, task string) error {
	var id string
	err := q.QueryRow(`SELECT a.id FROM epic_task_merge_attempts a LEFT JOIN epic_task_merge_observations o ON o.attempt_id=a.id
 WHERE a.epic_run_id=? AND (a.task_id=? OR o.id IS NULL OR json_extract(o.record_json,'$.in_epic') IS NOT 1) ORDER BY a.rowid LIMIT 1`, run, task).Scan(&id)
	if err == nil {
		return fmt.Errorf("epic merge attempt %s already recorded; reconcile its GitHub outcome", id)
	}
	if err == sql.ErrNoRows {
		return nil
	}
	return err
}

// InRun identifies work counted in the particular run, including after a
// re-approval (which keeps the run ID). A withdrawn run never grants work.
func InRun(q reviewrecord.Queryer, run, task string) (bool, error) {
	var yes bool
	err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM epic_task_merge_attempts a JOIN epic_task_merge_observations o ON o.attempt_id=a.id
 JOIN issues i ON i.id=a.task_id WHERE a.epic_run_id=? AND a.task_id=? AND i.status='in_epic' AND json_extract(o.record_json,'$.in_epic')=1 AND NOT EXISTS(SELECT 1 FROM epic_run_withdrawals w WHERE w.epic_run_id=a.epic_run_id))`, run, task).Scan(&yes)
	return yes, err
}

// CleanUpdates exposes active run receipts and any outstanding attempts after
// withdrawal, so the loop can recover before moving another branch.
func CleanUpdates(q reviewrecord.Queryer) ([]Receipt, error) {
	rows, err := q.Query(`SELECT a.id FROM epic_task_merge_attempts a LEFT JOIN epic_run_withdrawals w ON w.epic_run_id=a.epic_run_id
 LEFT JOIN epic_task_merge_observations o ON o.attempt_id=a.id WHERE a.task_id IS NULL AND (w.epic_run_id IS NULL OR o.id IS NULL) ORDER BY a.rowid`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	var receipts []Receipt
	for _, id := range ids {
		r, err := receipt(q, id)
		if err != nil {
			return nil, err
		}
		receipts = append(receipts, *r)
	}
	return receipts, nil
}
