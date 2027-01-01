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
