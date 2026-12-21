package reviewrecord

import (
	"database/sql"
	"encoding/json"
	"fmt"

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
		receipt, prior, err := previousDefaultReturn(conn, r.TaskID, h.HoldID)
		if err == sql.ErrNoRows {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("read default update ancestry: %w", err)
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

// Resumes replace the update hold after interruptions or lapses. Walk those
// same-task links to the nearest prior hand-off, which must have its own
// default-return receipt; an ordinary hand-off ends inheritance.
func previousDefaultReturn(conn Queryer, task, hold string) (string, string, error) {
	seen := map[string]bool{}
	for !seen[hold] {
		seen[hold] = true
		var previous string
		var receipt, prior sql.NullString
		err := conn.QueryRow(`SELECT p.id,d.record_json,h.record_json FROM holds c
			JOIN holds p ON p.id=c.replaces_hold_id AND p.task_id=c.task_id
			LEFT JOIN handoffs h ON h.hold_id=p.id AND h.task_id=p.task_id
			LEFT JOIN default_conflicts d ON d.hold_id=p.id AND d.task_id=p.task_id
				AND json_extract(d.record_json,'$.handoff_id')=h.id
			WHERE c.id=? AND c.task_id=?`, hold, task).Scan(&previous, &receipt, &prior)
		if err != nil {
			return "", "", err
		}
		if prior.Valid {
			if !receipt.Valid {
				return "", "", sql.ErrNoRows
			}
			return receipt.String, prior.String, nil
		}
		hold = previous
	}
	return "", "", sql.ErrNoRows
}
