package reviewrecord

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/policy"
)

// ReviewFingerprint preserves ordinary change fingerprints, including their
// size and object checks. A tree-neutral update repair still has work to
// review: its resolution of Git's automatic result and the exact histories it joins.
func ReviewFingerprint(root string, q Queryer, task, base, head string) (fingerprint.Result, error) {
	fp, err := fingerprint.Compute(root, base, head)
	var failure *fingerprint.Failure
	if !errors.As(err, &failure) || failure.Kind != fingerprint.EmptyChange {
		return fp, err
	}
	repair, readErr := readRepairBinding(q, task)
	if readErr != nil {
		return fp, readErr
	}
	if repair == nil || repair.Base != base || base == head {
		return fp, err
	}
	return repairBinding(*repair, head), nil
}

// ValidateReviewFingerprint scopes the exact-commit algorithm to a recorded
// update repair, and verifies its digest without Git during journal replay.
func ValidateReviewFingerprint(q Queryer, task string, fp fingerprint.Result) error {
	if fp.Algorithm == fingerprint.Algorithm {
		return nil
	}
	repair, err := readRepairBinding(q, task)
	if err != nil {
		return err
	}
	if repair == nil || fp.Base == fp.Head || fp != repairBinding(*repair, fp.Head) {
		return fmt.Errorf("review fingerprint differs from the pinned update repair")
	}
	return nil
}

func repairBinding(repair repairEndpoints, head string) fingerprint.Result {
	input := fmt.Sprintf("%s\n%s\n%s\n%s\n", fingerprint.RepairAlgorithm, repair.Base, repair.Main.Commit, head)
	return fingerprint.Result{Algorithm: fingerprint.RepairAlgorithm, Fingerprint: fmt.Sprintf("%x", sha256.Sum256([]byte(input))), Base: repair.Base, Head: head}
}

// Only the pinned endpoints enter the review fingerprint.
type repairEndpoints struct {
	Base string        `json:"base"`
	Main policy.Source `json:"main"`
}

func readRepairBinding(q Queryer, task string) (*repairEndpoints, error) {
	raw, err := epicrecord.ReadRepairJSON(q, task)
	if err != nil || raw == nil {
		return nil, err
	}
	var repair repairEndpoints
	if err := json.Unmarshal([]byte(*raw), &repair); err != nil {
		return nil, err
	}
	return &repair, nil
}
