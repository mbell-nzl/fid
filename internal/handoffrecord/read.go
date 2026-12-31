package handoffrecord

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/mbell-nzl/fid/internal/policy"
)

type Queryer interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

// SeparateReviewRequired uses the policy frozen at this hand-off, including
// the default of two Assured reviews for snapshots predating the setting.
func (h Record) SeparateReviewRequired(conn Queryer) (bool, error) {
	if h.Lane != "assured" {
		return false, nil
	}
	var raw string
	if err := conn.QueryRow(`SELECT effective_json FROM policy_snapshots WHERE sequence=?`, h.PolicySnapshot).Scan(&raw); err != nil {
		return false, fmt.Errorf("read hand-off review policy: %w", err)
	}
	var p policy.Effective
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return false, fmt.Errorf("decode hand-off review policy: %w", err)
	}
	return h.Target != nil || p.Lanes["assured"].SeparateReviewRequired(), nil
}

func Latest(conn Queryer, task string) (Record, error) {
	var raw string
	if err := conn.QueryRow(`SELECT record_json FROM handoffs WHERE task_id=? ORDER BY rowid DESC LIMIT 1`, task).Scan(&raw); err != nil {
		return Record{}, fmt.Errorf("review needs a hand-off: %w", err)
	}
	var h Record
	if err := json.Unmarshal([]byte(raw), &h); err != nil {
		return h, err
	}
	return h, nil
}
