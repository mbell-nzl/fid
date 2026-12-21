package reviewrecord

import (
	"database/sql"
	"encoding/json"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
)

// JudgeCurrent preserves the call only across default-behind returns whose
// entire chain kept the judged fingerprint. Other hand-offs earn a new call.
// Recorded bindings keep admission independent of historical git objects.
func JudgeCurrent(conn Queryer, r Round, h handoffrecord.Record, fp Binding) (bool, error) {
	if r.HandoffID == h.ID {
		return true, nil
	}
	if fp.Algorithm == "" || r.Binding.Algorithm != fp.Algorithm || r.Binding.Fingerprint != fp.Fingerprint {
		return false, nil
	}
	seen := map[string]bool{}
	for !seen[h.ID] {
		seen[h.ID] = true
		var receipt, prior string
		err := conn.QueryRow(`SELECT d.record_json,p.record_json FROM holds c
			JOIN default_conflicts d ON d.hold_id=c.replaces_hold_id
			JOIN handoffs p ON p.id=json_extract(d.record_json,'$.handoff_id')
			WHERE c.id=? AND d.task_id=?`, h.HoldID, r.TaskID).Scan(&receipt, &prior)
		if err == sql.ErrNoRows {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		var e defaultconflict.Record
		if err := json.Unmarshal([]byte(receipt), &e); err != nil {
			return false, err
		}
		if e.Cause != "default-behind" || e.Binding.Algorithm != fp.Algorithm || e.Binding.Fingerprint != fp.Fingerprint {
			return false, nil
		}
		if err := json.Unmarshal([]byte(prior), &h); err != nil {
			return false, err
		}
		if h.ID == r.HandoffID {
			return true, nil
		}
	}
	return false, nil
}
