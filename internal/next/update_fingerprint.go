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

// Observe the pending return and committed comparison before the loop's
// clean-update shortcut. The latest hand-off retains the return receipt across
// replacement holds; a new ordinary hand-off ends that provenance. Unknown or
// changed evidence cannot authorize the shortcut.
func observeDefaultUpdate(root string, conn reviewrecord.Queryer, task string) (*defaultconflict.Evidence, *bool, error) {
	h, err := reviewrecord.LatestHandoff(conn, task)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var raw string
	err = conn.QueryRow(`SELECT record_json FROM default_conflicts WHERE hold_id=? AND task_id=?`, h.HoldID, task).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var r defaultconflict.Record
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, nil, err
	}
	if r.Cause == "default-conflict" {
		return &r.Evidence, nil, nil
	}
	if r.Cause != "default-behind" {
		return nil, nil, nil
	}
	unchanged := false
	comparison, err := policy.Compare(root, task)
	if err == nil && comparison.Base == r.DefaultCommit {
		fp, err := fingerprint.Compute(root, comparison.Base, comparison.Head)
		unchanged = err == nil && fp.Algorithm == r.Binding.Algorithm && fp.Fingerprint == r.Binding.Fingerprint
	}
	return &r.Evidence, &unchanged, nil
}
