package epicreview

import (
	"fmt"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// Admit is used for live append, journal replay and archive import. The
// writer observes the branch tip locally; historical admission needs only
// the recorded commit identity and the plan and review history at this event.
func Admit(q reviewrecord.Queryer, r Record) error {
	if err := r.Validate(); err != nil {
		return err
	}
	b := r.Binding
	run, err := epicrun.ValidateRecordedApproval(q, b.EpicID, b.RunID, b.ApprovalID)
	if err != nil {
		return err
	}
	if r.Landing != nil {
		if err := admitPage(q, run, r); err != nil {
			return err
		}
	}
	// Session independence spans every run of the epic. Only receipts for the
	// exact binding count toward evidence for the current landing.
	records, err := readRecords(q.Query(`SELECT r.record_json FROM epic_landing_reviews r
 JOIN epic_runs e ON e.id=r.epic_run_id WHERE e.epic_id=? ORDER BY r.rowid`, b.EpicID))
	if err != nil {
		return err
	}
	current := map[string]Record{}
	for _, prior := range records {
		if prior.Binding == b {
			if prior.Kind == r.Kind {
				return fmt.Errorf("epic %s already recorded for this approval and head", r.Kind)
			}
			if sameLanding(prior, r) {
				current[prior.Kind] = prior
			}
		}
		if r.Review != nil && prior.Review != nil && r.Review.Reviewer.SessionID == prior.Review.Reviewer.SessionID {
			return fmt.Errorf("whole-epic review requires a fresh session")
		}
	}
	if r.Review != nil {
		if err := independent(q, run, r.Review.Reviewer); err != nil {
			return err
		}
	}
	if r.Landing != nil && r.Kind != nextReview(current) {
		return fmt.Errorf("whole-epic review expected %s before %s", nextReview(current), r.Kind)
	}
	if r.Landing != nil && r.Kind == Rollback && r.Rollback != current[Primary].Assessment.Rollback {
		return fmt.Errorf("rollback differs from the primary reviewer's plan")
	}
	if r.Kind == Separate && !approved(current[Primary]) {
		return fmt.Errorf("separate epic review requires an approving primary review of this head")
	}
	if r.Kind == Judge && !reviewsComplete(current) {
		return fmt.Errorf("epic judge requires two approving reviews and rollback evidence for this head")
	}
	return nil
}

func sameLanding(a, b Record) bool {
	if a.Landing == nil || b.Landing == nil {
		return a.Landing == nil && b.Landing == nil
	}
	return *a.Landing == *b.Landing
}

func admitPage(q reviewrecord.Queryer, run epicrun.Permission, r Record) error {
	if _, err := epicmerge.AdmitLanding(q, *r.Landing); err != nil {
		return err
	}
	if r.Assessment == nil {
		return nil
	}
	if err := r.Assessment.validateLater(run.Plan.Snapshot.Validations); err != nil {
		return err
	}
	// Replay can confirm the commits named by merge receipts without Git.
	// The live writer and current page reader check the entire Git range.
	merges, err := epicmerge.RunReceipts(q, run.ID)
	if err != nil {
		return err
	}
	for _, receipt := range merges {
		if receipt.Observation == nil || !receipt.Observation.InEpic {
			continue
		}
		for _, commit := range []string{receipt.Observation.Commit.SHA, receipt.Attempt.Permit.Request.Head} {
			if _, ok := r.Assessment.Commits[commit]; !ok {
				return fmt.Errorf("primary epic review must account for every epic commit (missing recorded commit %s)", commit)
			}
		}
	}
	return nil
}

func approved(r Record) bool {
	return r.Review != nil && r.Review.Verdict == "APPROVE"
}

func reviewsComplete(records map[string]Record) bool {
	return approved(records[Primary]) && approved(records[Separate]) && strings.TrimSpace(records[Rollback].Rollback) != ""
}

// A task's builder is attributed by hold actor, as in task review admission.
// The loop also records its fresh session UUID in the start, check, hand-off,
// waiting, usage and review.record idempotency keys (including the loop
// default-update keys). Check them so relabelling the actor cannot reuse a
// recorded session. A check key can point to the request itself or its latest
// check start. A waiting question or usage can be the only record naming a
// resumed builder. The review.record key names the launched session even if
// the reviewer input gives a different session ID. A task reviewer may return
// in a new session under the same configured actor.
func independent(q reviewrecord.Queryer, run epicrun.Permission, reviewer reviewrecord.Reviewer) error {
	ids, err := epicrun.EpicRepairIDs(q, run.EpicID)
	if err != nil {
		return err
	}
	for _, task := range run.Plan.Snapshot.Tasks {
		if task.Kind == "task" {
			ids = append(ids, task.ID)
		}
	}
	for _, taskID := range ids {
		taskCheckPrefix := reviewer.SessionID + "-check-" // numbered checks and capture retries
		var built, used, reviewed bool
		err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM holds WHERE task_id=? AND (actor=? OR id=?))
 OR EXISTS(SELECT 1 FROM idempotency_results WHERE result_entity_id=? AND
 ((operation_scope LIKE 'task.start:%' AND idempotency_key=?) OR
 (operation_scope LIKE 'task.handoff:%' AND idempotency_key IN (?,?))))
 OR EXISTS(SELECT 1 FROM idempotency_results i
 JOIN holds h ON h.id=i.result_entity_id
 WHERE h.task_id=? AND i.operation_scope LIKE 'hold.park:%' AND i.idempotency_key=?)
 OR EXISTS(SELECT 1 FROM idempotency_results i
 LEFT JOIN check_starts s ON s.id=i.result_entity_id
 JOIN check_requests c ON c.id=COALESCE(s.request_id,i.result_entity_id)
 WHERE c.task_id=? AND i.operation_scope LIKE 'check.execute:%' AND
 (i.idempotency_key IN (?,?,?) OR substr(i.idempotency_key,1,length(?))=?)),
 EXISTS(SELECT 1 FROM idempotency_results i
 JOIN usage_sessions u ON u.id=i.result_entity_id
 WHERE u.task_id=? AND i.operation_scope LIKE 'usage.record:%' AND i.idempotency_key=?),
 EXISTS(SELECT 1 FROM idempotency_results i
 JOIN review_rounds r ON r.id=i.result_entity_id
 WHERE r.task_id=? AND i.operation_scope LIKE 'review.record:%' AND i.idempotency_key=?)`,
			taskID, reviewer.Actor, reviewer.SessionID, taskID, reviewer.SessionID+"-start", reviewer.SessionID+"-handoff", reviewer.SessionID+"-update-handoff",
			taskID, reviewer.SessionID+"-waiting",
			taskID, reviewer.SessionID+"-check", reviewer.SessionID+"-update-check", reviewer.SessionID+"-update-check-capture-retry",
			taskCheckPrefix, taskCheckPrefix,
			taskID, reviewer.SessionID+"-usage", taskID, reviewer.SessionID).Scan(&built, &used, &reviewed)
		if err != nil {
			return err
		}
		if built {
			return fmt.Errorf("whole-epic reviewer built task %s", taskID)
		}
		if used {
			return fmt.Errorf("whole-epic reviewer has a recorded session for task %s", taskID)
		}
		rounds, err := reviewrecord.Read(q, taskID)
		if err != nil {
			return err
		}
		for _, round := range rounds {
			reviewed = reviewed || round.Reviewer.SessionID == reviewer.SessionID
		}
		if reviewed {
			return fmt.Errorf("whole-epic reviewer already reviewed task %s in this session", taskID)
		}
		var claimed bool
		if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM review_claims WHERE task_id=? AND id=?)`, taskID, reviewer.SessionID).Scan(&claimed); err != nil {
			return err
		}
		if claimed {
			return fmt.Errorf("whole-epic reviewer already held a review of task %s", taskID)
		}
	}
	return nil
}

// AdmitAnswer binds disclosure to one recorded judge and a person's answer.
// A new head or run has a different judge receipt, which remains sealed.
func AdmitAnswer(q reviewrecord.Queryer, answer Answer) error {
	if err := answer.Validate(); err != nil {
		return err
	}
	var raw string
	if err := q.QueryRow(`SELECT record_json FROM epic_landing_reviews WHERE id=?`, answer.JudgeID).Scan(&raw); err != nil {
		return fmt.Errorf("read answered epic judge: %w", err)
	}
	r, err := decodeRecord(raw)
	if err != nil {
		return err
	}
	if r.Kind != Judge || r.Binding != answer.Binding {
		return fmt.Errorf("answer differs from the recorded epic judge")
	}
	prior, err := readAnswer(q, r.ID)
	if err != nil {
		return err
	}
	if prior != nil {
		return fmt.Errorf("epic judge already has a person's answer")
	}
	return nil
}
