package epicplan

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/db"
)

// Views evaluates immutable results against today's validation revisions and
// completed task merges. A failure replaces an earlier pass for that revision.
func Views(q Queryer, epic string, roots ...string) ([]View, error) {
	list, _, _, err := Read(q, epic)
	if err != nil {
		return nil, err
	}
	merges, mergeErr := Merges(q, epic)
	closed, err := readCloseBinding(q, epic)
	if err != nil {
		return nil, err
	}
	views := []View{}
	for _, v := range list {
		view := View{Validation: v, State: "missing"}
		var raw string
		err := q.QueryRow(`SELECT record_json FROM epic_validation_results WHERE epic_id=? AND ordinal=? ORDER BY rowid DESC LIMIT 1`, epic, v.Ordinal).Scan(&raw)
		if err == nil {
			var p Pass
			if err := json.Unmarshal([]byte(raw), &p); err != nil {
				return nil, err
			}
			view.Pass = &p
			view.State = "failed"
			if p.Outcome == "passed" {
				view.State = "current"
			}
			if p.Generation != v.Generation || mergeErr != nil || !coversMerges(p, merges, closed, roots) {
				view.State = "stale"
			}
		} else if err != sql.ErrNoRows {
			return nil, err
		}
		if profile, ok := strings.CutPrefix(v.Verifier, "review:"); ok {
			rows, err := q.Query(`SELECT r.id,r.record_json FROM review_rounds r JOIN issues t ON t.id=r.task_id WHERE t.parent_id=? ORDER BY r.rowid`, epic)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var id, data string
				if err := rows.Scan(&id, &data); err != nil {
					_ = rows.Close()
					return nil, err
				}
				var r struct {
					Profiles []string `json:"profiles"`
				}
				if err := json.Unmarshal([]byte(data), &r); err != nil {
					_ = rows.Close()
					return nil, err
				}
				if slices.Contains(r.Profiles, profile) {
					view.Rounds = append(view.Rounds, id)
				}
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return nil, err
			}
			_ = rows.Close()
		}
		views = append(views, view)
	}
	return views, nil
}

// BlockerExceptions gates acceptance using the link's recorded exception.
// Started work carries on even when the original epic's approval has since
// lapsed or been superseded. Unstarted work needs a current approval.
func BlockerExceptions(q db.Queryer) (map[string]bool, error) {
	rows, err := q.Query(`SELECT e.issue_id,d.subject_id,i.status IN ('in_progress','in_review')
 FROM epic_blocker_exceptions e JOIN person_decisions d ON d.id=e.decision_id
 JOIN issues i ON i.id=e.issue_id
 WHERE e.target_id IS NOT NULL AND (i.status IN ('in_progress','in_review')
 OR d.id=(SELECT id FROM person_decisions WHERE kind='approve-epic' AND subject_id=d.subject_id ORDER BY rowid DESC LIMIT 1))
 UNION
 SELECT b.id,d.subject_id,1 FROM person_decisions d
 JOIN issues b ON b.parent_id=d.subject_id AND b.kind='task' AND b.status IN ('in_progress','in_review')
 JOIN links l ON ((l.from_id=b.id AND l.relation='blocks') OR (l.to_id=b.id AND l.relation='blocked_by')) AND l.from_type='issue' AND l.to_type='issue'
 JOIN issues t ON t.id=CASE WHEN l.relation='blocks' THEN l.to_id ELSE l.from_id END AND t.kind='task' AND t.parent_id=d.subject_id
 WHERE d.kind='approve-epic' AND json_extract(d.binding_json,'$.snapshot') IS NULL
 AND d.id=(SELECT id FROM person_decisions WHERE kind='approve-epic' AND subject_id=d.subject_id ORDER BY rowid DESC LIMIT 1)`)
	if err != nil {
		return nil, err
	}
	type candidate struct {
		id, epic string
		started  bool
	}
	candidates := []candidate{}
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.epic, &c.started); err != nil {
			_ = rows.Close()
			return nil, err
		}
		candidates = append(candidates, c)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	result := map[string]bool{}
	current := map[string]bool{}
	for _, c := range candidates {
		if c.started {
			result[c.id] = true
			continue
		}
		allowed, found := current[c.epic]
		if !found {
			a, err := Current(q, c.epic)
			if err != nil {
				return nil, err
			}
			allowed = a.State == "current"
			current[c.epic] = allowed
		}
		result[c.id] = allowed
	}
	return result, nil
}

func Missing(q Queryer, epic string, roots ...string) ([]string, error) {
	a, err := Current(q, epic)
	if err != nil {
		return nil, err
	}
	missing := []string{}
	if a.State != "current" {
		missing = append(missing, "approval: "+a.State)
	}
	views, err := Views(q, epic, roots...)
	if err != nil {
		return nil, err
	}
	for _, v := range views {
		if v.State != "current" {
			missing = append(missing, fmt.Sprintf("%s %s: %s", v.ID, v.Verifier, v.State))
		}
	}
	return missing, nil
}
