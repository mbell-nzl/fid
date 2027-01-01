package epicrecord

import (
	"database/sql"
	"fmt"
)

// UnreconciledMergeAttempt names an attempt for a task or epic whose outcome
// is unknown or records work merged before landing. Leave the other ID empty
// to narrow the lookup. A confirmed unmerged closure needs no reconciliation
// for these purposes. Pass the current run ID as exceptRunID when renewing its plan.
// Historical archive projections can predate the attempt tables.
func UnreconciledMergeAttempt(q interface{ QueryRow(string, ...any) *sql.Row }, taskID, epicID, exceptRunID string) (string, error) {
	var installed bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='epic_task_merge_attempts' AND type='table')`).Scan(&installed); err != nil || !installed {
		return "", err
	}
	var id string
	err := q.QueryRow(`SELECT a.id FROM epic_task_merge_attempts a
 JOIN epic_runs r ON r.id=a.epic_run_id LEFT JOIN issues i ON i.id=a.task_id
 LEFT JOIN epic_task_merge_observations o ON o.attempt_id=a.id
 WHERE (a.task_id=? OR r.epic_id=? OR i.parent_id=?) AND a.epic_run_id<>?
 AND (o.id IS NULL OR json_extract(o.record_json,'$.state') IS NOT 'CLOSED')
 ORDER BY a.rowid LIMIT 1`, taskID, epicID, epicID, exceptRunID).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return id, err
}

// RequireReconciledTaskMerge protects the hand-off and its reservation from
// being returned or replaced while an attempt may already have landed.
func RequireReconciledTaskMerge(q interface{ QueryRow(string, ...any) *sql.Row }, taskID string) error {
	attempt, err := UnreconciledMergeAttempt(q, taskID, "", "")
	if err != nil {
		return err
	}
	if attempt != "" {
		return fmt.Errorf("epic merge attempt %s requires reconciliation", attempt)
	}
	return nil
}
