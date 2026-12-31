package epicrun

import (
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/fingerprint"
)

// ReviewFingerprint preserves ordinary change fingerprints, including their
// size and object checks. A tree-neutral conflict repair still has work to
// review: its choice of resolution and the exact histories it joins.
func ReviewFingerprint(root string, q epicplan.Queryer, task, base, head string) (fingerprint.Result, error) {
	fp, err := fingerprint.Compute(root, base, head)
	var failure *fingerprint.Failure
	if !errors.As(err, &failure) || failure.Kind != fingerprint.EmptyChange {
		return fp, err
	}
	repair, readErr := ReadRepair(q, task)
	if readErr != nil {
		return fp, readErr
	}
	if repair == nil || len(repair.Conflicts) == 0 || repair.Base != base || base == head {
		return fp, err
	}
	return repairBinding(*repair, head), nil
}

// ValidateReviewFingerprint scopes the exact-commit algorithm to a recorded
// conflict repair, and verifies its digest without Git during journal replay.
func ValidateReviewFingerprint(q epicplan.Queryer, task string, fp fingerprint.Result) error {
	if fp.Algorithm == fingerprint.Algorithm {
		return nil
	}
	repair, err := ReadRepair(q, task)
	if err != nil {
		return err
	}
	if repair == nil || len(repair.Conflicts) == 0 || fp.Base == fp.Head || fp != repairBinding(*repair, fp.Head) {
		return fmt.Errorf("review fingerprint differs from the pinned conflict repair")
	}
	return nil
}

func repairBinding(repair Repair, head string) fingerprint.Result {
	input := fmt.Sprintf("%s\n%s\n%s\n%s\n", fingerprint.RepairAlgorithm, repair.Base, repair.Main.Commit, head)
	return fingerprint.Result{Algorithm: fingerprint.RepairAlgorithm, Fingerprint: fmt.Sprintf("%x", sha256.Sum256([]byte(input))), Base: repair.Base, Head: head}
}
