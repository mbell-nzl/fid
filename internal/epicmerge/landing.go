package epicmerge

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// AdmitLanding establishes the ledger facts common to all landing evidence.
// Replay needs no local Git objects. Live callers also compare the fetched
// tips and tree to the binding before writing.
func AdmitLanding(q reviewrecord.Queryer, b epicrecord.LandingBinding) (epicrun.Permission, error) {
	if !b.Valid() {
		return epicrun.Permission{}, fmt.Errorf("invalid epic landing binding")
	}
	run, err := epicrun.ValidateRecordedApproval(q, b.EpicID, b.RunID, b.ApprovalID)
	if err != nil {
		return run, err
	}
	finished, err := UpdateSlot(q, run)
	if err != nil {
		return run, err
	}
	if !finished {
		return run, fmt.Errorf("landing evidence requires all planned tasks in the epic")
	}
	if err := requireAccountedBase(q, run, b.Head); err != nil {
		return run, err
	}
	receipts, err := RunReceipts(q, run.ID)
	if err != nil {
		return run, err
	}
	if len(receipts) > 0 && receipts[len(receipts)-1].Observation.Commit.Tree != b.Tree {
		return run, fmt.Errorf("landing tree differs from the accounted epic tip")
	}
	return run, nil
}

// Automatic landing returns spend the run's own budget, even after their
// repair tasks merge. A combined review and CI return reserves one repair.
// The source predicate also leaves person send-backs outside this budget.
func automaticLandingReturn(r epicrun.Repair) bool {
	return r.LandingFix != nil && (r.LandingFix.ReviewID != "" || r.LandingFix.Failure != nil)
}

// The writer snapshots current default policy under the same lock as repair
// creation. The ledger can therefore enforce the cap on append and replay
// without consulting Git, using the policy in effect at that event.
func admitLandingRework(q reviewrecord.Queryer, run epicrun.Permission) error {
	var cap int64
	var ref string
	if err := q.QueryRow(`SELECT source_ref,json_extract(effective_json,'$.lanes.assured.rework_cap')
		FROM policy_snapshots ORDER BY sequence DESC LIMIT 1`).Scan(&ref, &cap); err != nil {
		return fmt.Errorf("read landing rework policy: %w", err)
	}
	if ref != run.Base.Ref || cap < 0 {
		return fmt.Errorf("landing rework requires the recorded default policy")
	}
	repairs, err := epicrun.Repairs(q, run.ID)
	if err != nil {
		return err
	}
	var count int64
	for _, repair := range repairs {
		if automaticLandingReturn(repair) {
			count++
		}
	}
	if count >= cap {
		return fmt.Errorf("%s reached its landing rework cap (%d automatic returns, cap %d)", run.EpicID, count, cap)
	}
	return nil
}
