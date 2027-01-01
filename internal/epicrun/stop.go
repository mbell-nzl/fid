package epicrun

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reworkrecord"
)

// Stop explains a run-wide refusal and the person's next action.
type Stop struct {
	Summary string `json:"summary"`
	Action  string `json:"next_action"`
}

func RecordedStop(q epicplan.Queryer, run Permission) (*Stop, error) {
	if run.Plan.Snapshot == nil {
		return nil, fmt.Errorf("epic run has no full plan binding")
	}
	if observed, err := ActiveObservedStop(q, run.ID); err != nil {
		return nil, err
	} else if observed != nil {
		return observed.View(run), nil
	}

	if stop, err := mergerecord.ActiveStop(q); err != nil {
		return nil, err
	} else if stop != "" {
		return &Stop{Summary: "automatic merges stopped by " + stop + ", pending a person clearing the failed default branch CI stop.", Action: clearCIAction}, nil
	}
	if stop, err := mergeObservationStop(q, run); err != nil || stop != nil {
		return stop, err
	}
	tasks, err := stopTaskIDs(q, run)
	if err != nil {
		return nil, err
	}
	for _, task := range tasks {
		holds, err := JudgeHolds(q, task, *run.Target())
		if err != nil {
			return nil, err
		}
		if len(holds) >= 2 {
			return &Stop{Summary: fmt.Sprintf("%s received a second judge HOLD (%s), so withdraw the run to resolve the fault.", task, holds[1].Reason), Action: withdrawAction(run)}, nil
		}
		if stop, err := taskStop(q, run, task); err != nil || stop != nil {
			return stop, err
		}
	}
	return nil, nil
}

// Repairs belong to the run even though they are outside the frozen plan.
func stopTaskIDs(q epicplan.Queryer, run Permission) ([]string, error) {
	var tasks []string
	for _, task := range run.Plan.Snapshot.Tasks {
		if task.Kind == "task" {
			tasks = append(tasks, task.ID)
		}
	}
	repairs, err := Repairs(q, run.ID)
	if err != nil {
		return nil, err
	}
	for _, repair := range repairs {
		tasks = append(tasks, repair.RepairID)
	}
	return tasks, nil
}

func withdrawAction(run Permission) string {
	return fmt.Sprintf(`fid epic withdraw %s --actor human:<name> --reason "<why>"`, run.EpicID)
}

func requireNoRecordedStop(q epicplan.Queryer, run Permission) error {
	stop, err := RecordedStop(q, run)
	if err != nil {
		return err
	}
	if stop != nil {
		return fmt.Errorf("%s", stop.Summary)
	}
	return nil
}

const clearCIAction = `fid merge clear --actor human:<name> --reason "<why>"`

func taskStop(q epicplan.Queryer, run Permission, task string) (*Stop, error) {
	var state string
	if err := q.QueryRow(`SELECT status FROM issues WHERE id=?`, task).Scan(&state); err != nil {
		return nil, err
	}
	if state == "done" || state == "cancelled" || state == "in_epic" {
		return nil, nil
	}
	var question string
	err := q.QueryRow(`SELECT text FROM questions WHERE task_id=? AND resolved_at IS NULL ORDER BY rowid LIMIT 1`, task).Scan(&question)
	if err == nil {
		return &Stop{Summary: fmt.Sprintf("%s is waiting for an answer to %q and will resume after the question is answered.", task, question), Action: fmt.Sprintf(`fid answer %s "<answer>" --actor human:<name>`, task)}, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	h, err := reviewrecord.LatestHandoff(q, task)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if state == "in_review" && run.Target().Equal(h.Target) {
		frozen, err := frozenPolicy(q, h)
		if err != nil {
			return nil, err
		}
		prior, err := LatestCheckPathReturn(q, task, *h.Target)
		if err != nil {
			return nil, err
		}
		var target []string
		if prior != nil {
			var priorBase string
			if err := q.QueryRow(`SELECT json_extract(record_json,'$.base') FROM handoffs WHERE id=?`, prior.HandoffID).Scan(&priorBase); err != nil {
				return nil, err
			}
			if priorBase == h.Base {
				target = prior.TargetBlockedPaths
			}
		}
		reason, hard, err := PathProblem(q, h, run, frozen, nil, target)
		if err != nil {
			return nil, err
		}
		if reason != "" && (hard || prior != nil) {
			return pathStop(run, task, reason), nil
		}
		hold, err := reviewrecord.LatestHold(q, h.ID)
		if err != nil {
			return nil, err
		}
		if hold != nil {
			return &Stop{Summary: fmt.Sprintf("%s is held by %s (%s), so withdraw the run to resolve the hold.", task, hold.Actor, hold.Reason), Action: withdrawAction(run)}, nil
		}
	}
	if state != "in_progress" {
		return nil, nil
	}
	frozen, err := frozenPolicy(q, h)
	if err != nil {
		return nil, err
	}
	limit, err := reworkrecord.ForHandoff(q, h, frozen)
	if err != nil || !limit.Reached() {
		return nil, err
	}
	return &Stop{Summary: fmt.Sprintf("%s reached its rework cap (%d returns, cap %d) and needs an allowance to resume the run.", task, limit.Count, limit.Cap), Action: fmt.Sprintf(`fid rework allow %s --rounds <n> --actor human:<name> --reason "<why>"`, task)}, nil
}

func pathStop(run Permission, task, reason string) *Stop {
	return &Stop{Summary: fmt.Sprintf("%s: %s, so withdraw the run to resolve the restricted change.", task, reason), Action: withdrawAction(run)}
}

// LivePathStop also accounts for a restriction introduced on main or retained
// on the target after the current hand-off's policy snapshot. A missing
// comparison is handled by branch verification and never grants a merge.
func LivePathStop(q epicplan.Queryer, root string, run Permission) (*Stop, error) {
	tasks, err := stopTaskIDs(q, run)
	if err != nil {
		return nil, err
	}
	for _, task := range tasks {
		var state string
		if err := q.QueryRow(`SELECT status FROM issues WHERE id=?`, task).Scan(&state); err != nil {
			return nil, err
		}
		if state != "in_review" {
			continue
		}
		h, err := reviewrecord.LatestHandoff(q, task)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !run.Target().Equal(h.Target) {
			continue
		}
		prior, err := LatestCheckPathReturn(q, task, *h.Target)
		if err != nil {
			return nil, err
		}
		if prior == nil {
			continue
		} // Hard signed restrictions were checked above.
		problem, _, err := ReadPathProblem(q, root, run, h)
		if err != nil {
			continue
		} // The verifier refuses missing branch evidence.
		if problem != nil {
			return pathStop(run, task, problem.Reason), nil
		}
	}
	return nil, nil
}

// A confirmed mismatch is already a durable observation. It stops the run
// even if the Git objects that exposed it have since been removed.
func mergeObservationStop(q epicplan.Queryer, run Permission) (*Stop, error) {
	var installed bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='epic_task_merge_observations')`).Scan(&installed); err != nil || !installed {
		return nil, err
	}
	var attempt, commit, task string
	err := q.QueryRow(`SELECT a.id,json_extract(o.record_json,'$.commit.sha'),COALESCE(a.task_id,?) FROM epic_task_merge_attempts a JOIN epic_task_merge_observations o ON o.attempt_id=a.id
 WHERE a.epic_run_id=? AND json_extract(o.record_json,'$.state')='MERGED' AND json_extract(o.record_json,'$.in_epic') IS NOT 1 ORDER BY a.rowid LIMIT 1`, run.EpicID, run.ID).Scan(&attempt, &commit, &task)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Stop{Summary: fmt.Sprintf("%s merge attempt %s recorded unaccounted commit %s, so reconcile the merge and withdraw the run.", task, attempt, commit), Action: withdrawAction(run)}, nil
}
