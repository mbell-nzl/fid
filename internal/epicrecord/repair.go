package epicrecord

import "database/sql"

// ReadRepairJSON supplies the recorded repair to the run and review readers,
// including when an older projection predates repairs.
func ReadRepairJSON(q interface{ QueryRow(string, ...any) *sql.Row }, task string) (*string, error) {
	var installed bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='epic_run_repairs' AND type='table')`).Scan(&installed); err != nil || !installed {
		return nil, err
	}
	var raw string
	err := q.QueryRow(`SELECT record_json FROM epic_run_repairs WHERE id=?`, task).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &raw, nil
}
