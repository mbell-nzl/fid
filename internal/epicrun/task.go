package epicrun

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
)

func (r Record) Target() *epicrecord.TaskTarget {
	return &epicrecord.TaskTarget{RunID: r.ID, Branch: r.Branch}
}

// ContainsTask uses the frozen membership, even if a person subsequently
// moves the task to another epic. A new task in the live epic must also wait
// for the changed plan to be approved before it can take any route.
func (r Record) ContainsTask(task string) bool {
	if r.Plan.Snapshot == nil {
		return false
	}
	member := r.Plan.Snapshot.Task(task)
	return member != nil && member.Kind == "task"
}

// TaskRuns holds the run records for one projection read. The planner reuses
// the same lookup for all tasks, including tasks outside the current run.
type TaskRuns struct {
	open      *Permission
	withdrawn []Permission
}

func ReadTaskRuns(q epicplan.Queryer) (TaskRuns, error) {
	var runs TaskRuns
	installed, err := storageInstalled(q)
	if err != nil || !installed {
		return runs, err
	}
	rows, err := q.Query(`SELECT r.id,r.epic_id,r.record_json,w.epic_run_id IS NOT NULL FROM epic_runs r LEFT JOIN epic_run_withdrawals w ON w.epic_run_id=r.id ORDER BY r.rowid DESC`)
	if err != nil {
		return runs, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, epic, raw string
		var withdrawn bool
		if err := rows.Scan(&id, &epic, &raw, &withdrawn); err != nil {
			return runs, err
		}
		run, err := decodeRecord(raw)
		if err != nil {
			return runs, err
		}
		if run.ID != id || run.EpicID != epic || run.Branch != "epic/"+epic || run.Plan.Snapshot == nil || run.Plan.Snapshot.Documents == nil {
			return runs, fmt.Errorf("epic run %s has no valid target and full plan binding", id)
		}
		if withdrawn {
			runs.withdrawn = append(runs.withdrawn, Approved(run, nil))
		} else {
			if runs.open != nil {
				return runs, fmt.Errorf("multiple open epic runs")
			}
			approved := Approved(run, nil)
			runs.open = &approved
		}
	}
	if err := rows.Err(); err != nil {
		return runs, err
	}
	if err := rows.Close(); err != nil {
		return runs, err
	}
	// Re-approval can extend the signed membership and change the brief.
	// Close the run query before reading history on the same connection.
	if runs.open != nil {
		if err := loadTaskApproval(q, runs.open); err != nil {
			return runs, err
		}
	}
	for i := range runs.withdrawn {
		if err := loadTaskApproval(q, &runs.withdrawn[i]); err != nil {
			return runs, err
		}
	}
	return runs, nil
}

func loadTaskApproval(q epicplan.Queryer, run *Permission) error {
	history, err := ReadReapprovals(q, run.ID)
	if err != nil {
		return err
	}
	*run = Approved(run.Record, history)
	return nil
}

// ForTask finds the run that owns a task's work from the shared ledger. A
// withdrawal ends permission, but cannot turn work covered by a run into
// ordinary work eligible to merge into the default branch.
func ForTask(q epicplan.Queryer, task string) (*Permission, error) {
	runs, err := ReadTaskRuns(q)
	if err != nil {
		return nil, err
	}
	var parent sql.NullString
	if runs.open != nil && !runs.open.ContainsTask(task) {
		if err := q.QueryRow(`SELECT parent_id FROM issues WHERE id=? AND kind='task'`, task).Scan(&parent); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return runs.ForTask(q, task, parent.String)
}

func storageInstalled(q epicplan.Queryer) (bool, error) {
	var installed bool
	err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='epic_runs' AND type='table')`).Scan(&installed)
	return installed, err
}

func (runs TaskRuns) ForTask(q epicplan.Queryer, task, parent string) (*Permission, error) {
	if runs.open == nil && len(runs.withdrawn) == 0 {
		return nil, nil
	}
	repair, err := ReadRepair(q, task)
	if err != nil {
		return nil, err
	}
	if repair != nil {
		if runs.open != nil && runs.open.ID == repair.RunID {
			return runs.open, nil
		}
		for _, withdrawn := range runs.withdrawn {
			if withdrawn.ID == repair.RunID {
				return &withdrawn, nil
			}
		}
		return nil, fmt.Errorf("repair %s has no recorded run", task)
	}
	if runs.open != nil && (runs.open.ContainsTask(task) || parent == runs.open.EpicID) {
		return runs.open, nil
	}
	var candidates []Permission
	for _, run := range runs.withdrawn {
		if run.ContainsTask(task) {
			candidates = append(candidates, run)
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	bound, err := recordedTaskRun(q, task, candidates)
	if err != nil || bound != nil {
		return bound, err
	}
	// Even without a target-bearing receipt, the frozen plan covered this
	// task. A builder may have held it before approval, or a claim may have
	// been interrupted before its binding was recorded. Only a new builder
	// claim demonstrably after the latest withdrawal permits ordinary work.
	latest := candidates[0]
	var claimedLater bool
	// The projection records insert order during live admission and replay.
	// Missing order evidence cannot establish a later claim. Review
	// reservations and heartbeats do not create builder holds.
	if err := q.QueryRow(`SELECT EXISTS(
 SELECT 1 FROM holds h
 JOIN projection_epic_work_order claim ON claim.kind='claim' AND claim.entity_id=h.id
 JOIN projection_epic_work_order withdrawal ON withdrawal.kind='withdrawal' AND withdrawal.entity_id=?
 WHERE h.task_id=? AND claim.sequence>withdrawal.sequence)`, latest.ID, task).Scan(&claimedLater); err != nil {
		return nil, err
	}
	if claimedLater {
		return nil, nil
	}
	return &latest, nil
}

// HasTaskReceipt reports whether work for this run is already durably bound.
func (r Permission) HasTaskReceipt(q epicplan.Queryer, task string) (bool, error) {
	bound, err := recordedTaskRun(q, task, []Permission{r})
	return bound != nil, err
}

func recordedTaskRun(q epicplan.Queryer, task string, candidates []Permission) (*Permission, error) {
	// Decode receipts using the same Go JSON keys as their admission readers.
	// A claim, a start, any check request and any hand-off can bind run work.
	rows, err := q.Query(`SELECT result_json FROM idempotency_results WHERE result_entity_id=? AND (operation_scope LIKE 'task.start:%' OR operation_scope LIKE 'next.claim:%')
 UNION ALL SELECT record_json FROM handoffs WHERE task_id=?
 UNION ALL SELECT start_json FROM check_starts WHERE task_id=?
 UNION ALL SELECT response_json FROM check_requests WHERE task_id=? AND response_json IS NOT NULL`, task, task, task, task)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	bound := map[epicrecord.TaskTarget]bool{}
	for rows.Next() {
		var raw string
		var receipt struct {
			Target *epicrecord.TaskTarget `json:"target"`
			Fields struct {
				Target *epicrecord.TaskTarget `json:"target"`
			} `json:"fields"`
		}
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
			return nil, err
		}
		for _, target := range []*epicrecord.TaskTarget{receipt.Target, receipt.Fields.Target} {
			if target != nil {
				bound[*target] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, run := range candidates {
		if bound[*run.Target()] {
			return &run, nil
		}
	}
	return nil, nil
}

// CurrentForTask is the live admission gate for build work. The target's
// identity remains available to callers even while the run is paused.
func CurrentForTask(q epicplan.Queryer, root, task string) (*Permission, error) {
	run, err := ForTask(q, task)
	if err != nil || run == nil {
		return run, err
	}
	current, err := RequireCurrent(q, root, run.EpicID, run.ID)
	if err != nil {
		return run, fmt.Errorf("%s targets %s: %w", task, run.Branch, err)
	}
	if err := TaskSlot(q, current.ID, task); err != nil {
		return run, err
	}
	return &current, nil
}

// ValidateTaskTarget checks a receipt against the ledger at the time of its
// admission. Replay needs no local Git objects or rehearsal build permission.
func ValidateTaskTarget(q epicplan.Queryer, task string, target *epicrecord.TaskTarget) (*Permission, error) {
	run, err := ForTask(q, task)
	if err != nil {
		return nil, err
	}
	if run == nil {
		if target != nil {
			return nil, fmt.Errorf("task %s has no recorded epic run", task)
		}
		return nil, nil
	}
	owns, err := run.OwnsTask(q, task)
	if err != nil {
		return nil, err
	}
	if !run.Target().Equal(target) || !owns {
		return nil, fmt.Errorf("task %s must target %s under run %s", task, run.Branch, run.ID)
	}
	withdrawal, err := ReadWithdrawal(q, run.ID)
	if err != nil {
		return nil, err
	}
	if withdrawal != nil {
		return nil, fmt.Errorf("task %s targets %s: epic run is withdrawn", task, run.Branch)
	}
	if err := requireNoRecordedStop(q, *run); err != nil {
		return nil, err
	}
	current, err := recordedPlanCurrent(q, *run)
	if err != nil {
		return nil, err
	}
	if !current {
		return nil, fmt.Errorf("task %s targets %s: epic run plan changed", task, run.Branch)
	}
	if err := TaskSlot(q, run.ID, task); err != nil {
		return nil, err
	}
	return run, nil
}

// ValidateRecordedApproval checks an epic-wide receipt's historical run and
// approval identity without consulting Git or the rehearsal runtime gate.
func ValidateRecordedApproval(q epicplan.Queryer, epic, runID, approvalID string) (Permission, error) {
	open, err := Open(q)
	if err != nil {
		return Permission{}, err
	}
	if open == nil || open.ID != runID || open.EpicID != epic {
		return Permission{}, fmt.Errorf("receipt requires the open epic run")
	}
	history, err := ReadReapprovals(q, runID)
	if err != nil {
		return Permission{}, err
	}
	run := Approved(*open, history)
	if run.ApprovalID != approvalID {
		return Permission{}, fmt.Errorf("receipt requires the current epic approval")
	}
	if err := requireNoRecordedStop(q, run); err != nil {
		return Permission{}, err
	}
	current, err := recordedPlanCurrent(q, run)
	if err != nil {
		return Permission{}, err
	}
	if !current {
		return Permission{}, fmt.Errorf("epic run plan changed")
	}
	return run, nil
}

func recordedPlanCurrent(q epicplan.Queryer, run Permission) (bool, error) {
	p, err := epicplan.Preview(q, run.EpicID)
	if err != nil {
		return false, err
	}
	if run.Plan.Snapshot == nil || run.Plan.Snapshot.Documents == nil {
		return false, fmt.Errorf("epic run has no full plan binding")
	}
	binding, err := epicplan.BoundRunDocuments(q, run.EpicID, p.Binding, run.Plan.Snapshot.Documents)
	return err == nil && p.State != "done" && p.State != "cancelled" && reflect.DeepEqual(binding, run.Plan) && slices.Equal(CancelledTasks(p), run.Cancelled), nil
}

// RefuseOrdinary keeps the existing merge and completion mechanisms away
// from run work. Epic merge permission and landing use their own records.
func RefuseOrdinary(q epicplan.Queryer, task string) error {
	run, err := ForTask(q, task)
	if err != nil {
		return err
	}
	if run != nil {
		return fmt.Errorf("task %s targets %s under epic run %s; ordinary merge and completion are unavailable", task, run.Branch, run.ID)
	}
	return nil
}
