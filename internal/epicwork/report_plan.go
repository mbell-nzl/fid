package epicwork

import (
	"encoding/json"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
)

// An active run's history supplies the confirmed plan and validation
// revisions. An ordinary approval, when present, is reported as history
// without evaluating its currency against the current run's plan.
func (r *reportReader) readPlanConfirmation(binding epicplan.Binding) (string, bool, error) {
	if r.landingRun != nil && r.landingRun.State != "withdrawn" {
		ordinary, err := epicplan.LatestApproval(r.conn, r.EpicID)
		if err != nil {
			return "", false, err
		}
		if ordinary.ID != "" {
			r.add(reportPlanChanges, "", "Ordinary epic approval history (before or alongside pre-approval)")
			if err := r.readApprovalHistory(); err != nil {
				return "", false, err
			}
			if err := r.readPlanBlockerExceptions(); err != nil {
				return "", false, err
			}
		}
		return r.landingRun.Run.ID, true, nil
	}
	ordinary, err := epicplan.Current(r.conn, r.EpicID, r.root)
	if err != nil {
		return "", false, err
	}
	if r.landingRun != nil && ordinary.ID == "" {
		r.add(reportPlanChanges, "", "ordinary epic approval missing after withdrawal")
		return r.landingRun.Run.ID, true, nil
	}
	return "", ordinary.ID != "", r.readPlanApprovals(ordinary, binding)
}

func (r *reportReader) readPlanApprovals(current epicplan.Approval, binding epicplan.Binding) error {
	if current.ID == "" {
		r.add(reportPlanChanges, "", "epic approval missing")
		r.add(reportPlanChanges, "", "full plan changes not known: no approved plan recorded")
		return nil
	}
	validationState := "current"
	if current.Binding.Generation != binding.Generation {
		validationState = "stale"
	}
	if current.Binding.Snapshot == nil {
		r.add(reportPlanChanges, "", "epic approval %s (%s, validation list %s) · %s · %s", current.ID, current.State, validationState, current.Actor, current.At)
	} else {
		r.add(reportPlanChanges, "", "epic approval %s (full plan %s, validation list %s) · %s · %s", current.ID, current.State, validationState, current.Actor, current.At)
	}
	if err := r.readApprovalHistory(); err != nil {
		return err
	}
	if err := r.readPlanBlockerExceptions(); err != nil {
		return err
	}
	if current.Binding.Snapshot != nil {
		for _, change := range current.Changes {
			r.add(reportPlanChanges, "", "%s · awaiting approval (since %s)", change, current.ID)
		}
	}
	return nil
}

// Compare successive approved snapshots, keeping the approval that confirmed
// each difference. A validation-only approval cannot establish an earlier full
// plan, and a first full-plan approval establishes only a baseline.
func (r *reportReader) readApprovalHistory() error {
	rows, err := r.conn.Query(`SELECT id,actor,decided_at,binding_json FROM person_decisions
 WHERE kind='approve-epic' AND subject_id=? ORDER BY rowid`, r.EpicID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var previous epicplan.Approval
	for rows.Next() {
		var a epicplan.Approval
		var raw string
		if err := rows.Scan(&a.ID, &a.Actor, &a.At, &raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &a.Binding); err != nil {
			return err
		}
		switch {
		case a.Binding.Snapshot == nil:
			r.add(reportPlanChanges, "", "%s · %s · %s · validation list only · full plan changes not known", a.ID, a.Actor, a.At)
		case previous.Binding.Snapshot == nil:
			r.add(reportPlanChanges, "", "first full-plan approval %s · %s · %s · plan changes not known before this approval", a.ID, a.Actor, a.At)
		default:
			r.add(reportPlanChanges, "", "full-plan approval %s · %s · %s", a.ID, a.Actor, a.At)
			for _, change := range epicplan.SnapshotChanges(*previous.Binding.Snapshot, *a.Binding.Snapshot) {
				r.add(reportPlanChanges, "", "%s · confirmed by approval %s · %s (since %s)", change, a.ID, a.Actor, previous.ID)
			}
		}
		previous = a
	}
	return rows.Err()
}

func (r *reportReader) readPlanBlockerExceptions() error {
	rows, err := r.conn.Query(`SELECT e.issue_id,e.target_id,e.decision_id,e.link_event_id
 FROM epic_blocker_exceptions e JOIN person_decisions d ON d.id=e.decision_id
 WHERE d.subject_id=? AND e.target_id IS NOT NULL ORDER BY e.rowid`, r.EpicID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var task, target, approval, event string
		if err := rows.Scan(&task, &target, &approval, &event); err != nil {
			return err
		}
		r.add(reportPlanChanges, task, "recorded blocker exception · blocks %s · under approval %s · link event %s", target, approval, event)
	}
	return rows.Err()
}

func (r *reportReader) readPreApproval() error {
	run, err := epicrun.Current(r.conn, r.root, r.EpicID)
	if err != nil || run == nil {
		return err
	}
	r.landingRun = run
	r.add(reportPlanChanges, "", "pre-approval %s (%s) · %s · %s · %s", run.Run.ID, run.State, run.Run.Actor, run.Run.At, run.Run.Reason)
	r.add(reportPlanChanges, "", "epic branch %s · starting %s %s · green push CI recorded", run.Run.Branch, run.Run.Base.Ref, run.Run.Base.Commit)
	approved := epicrun.Approved(run.Run, run.Reapprovals)
	for _, pattern := range approved.ProtectedPaths {
		r.add(reportRules, "", "Protected path %s", pattern)
	}
	for i, approval := range run.Reapprovals {
		r.add(reportPlanChanges, "", "re-approval %s · %s · %s · %s · plan source %s %s · green push CI recorded", approval.ID, approval.Actor, approval.At, approval.Reason, approval.Source.Ref, approval.Source.Commit)
		prior := epicrun.Approved(run.Run, run.Reapprovals[:i])
		for _, change := range epicrun.PlanChanges(prior, approval.Plan, approval.Cancelled, approval.ProtectedPaths) {
			r.add(reportPlanChanges, "", "%s · confirmed by re-approval %s · %s (since %s)", change, approval.ID, approval.Actor, prior.ApprovalID)
		}
		for _, c := range approval.Confirmations {
			brief := "no linked brief"
			if c.Brief.Path != "" {
				brief = c.Brief.Path + " · " + c.Brief.Commit + " · " + c.Brief.Digest
			}
			r.add(reportPlanChanges, c.TaskID, "still counts · %s brief %s · confirmed by re-approval %s", c.BriefVersion, brief, approval.ID)
		}
	}
	for _, change := range run.Changes {
		r.add(reportPlanChanges, "", "%s · under pre-approval %s", change, approved.ApprovalID)
	}
	if w := run.Withdrawal; w != nil {
		r.add(reportPlanChanges, "", "withdrawn by %s · %s · %s", w.Actor, w.At, w.Reason)
	}
	if err := r.reportUpdates(run.Run.ID); err != nil {
		return err
	}
	if err := r.reportLandingEvidence(run); err != nil {
		return err
	}
	return r.reportLandingReviews(run)
}
