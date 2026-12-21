package mergerecord

import (
	"database/sql"

	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// Intent attests the permission read immediately before an attempted merge.
// It has no effect until an observation matches both the hand-off and head.
type Intent struct {
	SourceRef     string               `json:"source_ref"`
	DefaultCommit string               `json:"default_commit"`
	ID            string               `json:"id"`
	TaskID        string               `json:"task_id"`
	HandoffID     string               `json:"handoff_id"`
	Head          string               `json:"head"`
	Actor         string               `json:"actor"`
	At            string               `json:"at"`
	Policy        policy.Effective     `json:"policy"`
	Binding       reviewrecord.Binding `json:"binding"`
}

// MatchingIntent never infers automatic attribution from the observer actor.
func MatchingIntent(conn Reader, handoff, head string) (string, error) {
	var id string
	err := conn.QueryRow(`SELECT id FROM automatic_merge_intents WHERE handoff_id=? AND head=?`, handoff, head).Scan(&id)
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
