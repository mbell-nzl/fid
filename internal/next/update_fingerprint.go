package next

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// Observe the current committed comparison before the loop's clean-update
// shortcut. Unknown or changed evidence cannot authorize that shortcut.
func updateFingerprint(root string, conn reviewrecord.Queryer, task string) (*bool, error) {
	h, err := reviewrecord.LatestHandoff(conn, task)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var raw string
	err = conn.QueryRow(`SELECT record_json FROM default_conflicts WHERE hold_id=? AND task_id=?`, h.HoldID, task).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r defaultconflict.Record
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, err
	}
	if r.Cause != "default-behind" {
		return nil, nil
	}
	unchanged := false
	comparison, err := policy.Compare(root, task)
	if err == nil && comparison.Base == r.DefaultCommit {
		fp, err := fingerprint.Compute(root, comparison.Base, comparison.Head)
		unchanged = err == nil && fp.Algorithm == r.Binding.Algorithm && fp.Fingerprint == r.Binding.Fingerprint
	}
	return &unchanged, nil
}
