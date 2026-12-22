package reviewrecord

import (
	"database/sql"
	"encoding/json"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
)

// BehindUpdateCount counts the consecutive completed default-behind updates
// that kept this fingerprint. Ordinary hand-offs, conflicts and edits end the
// chain. Resumed holds use the same ancestry as retained judge calls.
func BehindUpdateCount(conn Queryer, h handoffrecord.Record, fp Binding) (int64, error) {
	var count int64
	seen := map[string]bool{}
	for !seen[h.ID] {
		seen[h.ID] = true
		if b := h.JudgeBinding; b != nil && (b.Algorithm != fp.Algorithm || b.Fingerprint != fp.Fingerprint) {
			break
		}
		receipt, prior, err := previousDefaultReturn(conn, h.TaskID, h.HoldID)
		if err == sql.ErrNoRows {
			break
		}
		if err != nil {
			return 0, err
		}
		var r defaultconflict.Record
		if err := json.Unmarshal([]byte(receipt), &r); err != nil {
			return 0, err
		}
		if r.Cause != "default-behind" || r.Binding.Algorithm != fp.Algorithm || r.Binding.Fingerprint != fp.Fingerprint {
			break
		}
		count++
		if err := json.Unmarshal([]byte(prior), &h); err != nil {
			return 0, err
		}
	}
	return count, nil
}
