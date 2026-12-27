package mergerecord

import (
	"database/sql"

	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// Intent attests the permission read immediately before an attempted merge.
// A new intent is identified by a caller-supplied attempt key.
type Intent struct {
	SourceRef     string               `json:"source_ref"`
	DefaultCommit string               `json:"default_commit"`
	AttemptKey    string               `json:"attempt_key,omitempty"`
	ID            string               `json:"id"`
	TaskID        string               `json:"task_id"`
	HandoffID     string               `json:"handoff_id"`
	Head          string               `json:"head"`
	Actor         string               `json:"actor"`
	At            string               `json:"at"`
	Policy        policy.Effective     `json:"policy"`
	Binding       reviewrecord.Binding `json:"binding"`
}

// LegacyMatchingIntent is only for replaying historical merge observations.
func LegacyMatchingIntent(conn Reader, handoff, head string) (string, error) {
	var id string
	err := conn.QueryRow(`SELECT id FROM automatic_merge_intents WHERE handoff_id=? AND head=? AND json_extract(record_json,'$.attempt_key') IS NULL`, handoff, head).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return id, err
}

// ActiveStop returns the latest red result not covered by a person's clear.
func ActiveStop(conn Reader) (string, error) {
	var id string
	err := conn.QueryRow(`SELECT ci_id FROM automatic_merge_stops WHERE rowid > COALESCE((SELECT max(s.rowid) FROM automatic_merge_stops s JOIN automatic_merge_clears c ON c.stop_id=s.ci_id),0) ORDER BY rowid DESC LIMIT 1`).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return id, err
}
