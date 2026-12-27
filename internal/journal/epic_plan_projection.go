package journal

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/mbell-nzl/fid/internal/epicplan"
)

func planProjectionInstalled(tx *sql.Tx) (bool, error) {
	var installed bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='projection_planned_lanes')`).Scan(&installed)
	return installed, err
}

// The first automatic lane raise preserves the planned lane. A subsequent
// explicit issue lane edit replaces that plan. Replay derives the same facts.
func projectPlannedLane(tx *sql.Tx, event Event, effect Effect) error {
	if effect.Table != "issues" || effect.Op != "update" {
		return nil
	}
	if _, present := effect.Values["lane"]; !present {
		return nil
	}
	installed, err := planProjectionInstalled(tx)
	if err != nil || !installed {
		return err
	}
	switch event.EventType {
	case "task.handed-off":
		_, err = tx.Exec(`INSERT OR IGNORE INTO projection_planned_lanes(issue_id,lane)
 SELECT id,lane FROM issues WHERE id=?`, effect.PK["id"])
	case "issue.updated":
		_, err = tx.Exec(`DELETE FROM projection_planned_lanes WHERE issue_id=?`, effect.PK["id"])
	}
	return err
}

// Filing under a particular approval is a prerequisite for the exception.
// Record that fact when the issue is created, rather than inferring creation
// order from timestamps or from absence in the approved epic's task list.
func projectBlockerCandidate(tx *sql.Tx, event Event, id string) error {
	if event.ActorV2.ActorType != "agent" {
		return nil
	}
	installed, err := planProjectionInstalled(tx)
	if err != nil || !installed {
		return err
	}
	_, err = tx.Exec(`INSERT INTO epic_blocker_exceptions(issue_id,decision_id,created_event_id)
 SELECT i.id,d.id,? FROM issues i LEFT JOIN issues parent ON parent.id=i.parent_id
 JOIN issues epic ON epic.id=CASE WHEN i.kind='subtask' THEN parent.parent_id ELSE i.parent_id END
 JOIN person_decisions d ON d.id=(SELECT id FROM person_decisions WHERE kind='approve-epic' AND subject_id=epic.id ORDER BY rowid DESC LIMIT 1)
 WHERE i.id=? AND i.kind IN ('task','subtask') AND epic.kind='epic' AND epic.status NOT IN ('done','cancelled')
 AND json_type(d.binding_json,'$.snapshot')='object'`, event.EventID, id)
	return err
}

// A historical blocker can qualify at start or when a move brings it and
// its open target into the same epic. A later link can also qualify it,
// through recordEpicBlocker. None of these grant acceptance to an unstarted
// task.
func projectLegacyBlockerContinuation(tx *sql.Tx, event Event) error {
	if !event.IsV2() || event.EventType != "task.started" && event.EventType != "issue.moved" {
		return nil
	}
	installed, err := planProjectionInstalled(tx)
	if err != nil || !installed {
		return err
	}
	target := ""
	if event.EventType == "issue.moved" {
		target = event.Aggregate.ID
	}
	return recordLegacyBlockerContinuation(tx, event.EventID, event.Aggregate.ID, target)
}

// The old rule accepted a started agent-created blocker under either a
// current or a stale validation-only approval. Remember the first time that
// rule applies, so later approval, membership or link changes cannot strand it.
func recordLegacyBlockerContinuation(tx *sql.Tx, eventID, blocker, target string) error {
	_, err := tx.Exec(`INSERT INTO projection_legacy_blocker_continuations(issue_id,decision_id,qualification_event_id)
 SELECT b.id,d.id,? FROM issues b
 JOIN issue_creators c ON c.issue_id=b.id AND c.actor LIKE 'agent:%'
 JOIN person_decisions d ON d.id=(SELECT id FROM person_decisions WHERE kind='approve-epic' AND subject_id=b.parent_id ORDER BY rowid DESC LIMIT 1)
 JOIN links l ON ((l.from_id=b.id AND l.relation='blocks') OR (l.to_id=b.id AND l.relation='blocked_by'))
 AND l.from_type='issue' AND l.to_type='issue'
 JOIN issues t ON t.id=CASE WHEN l.relation='blocks' THEN l.to_id ELSE l.from_id END
 WHERE (b.id=? OR t.id=?) AND b.kind='task' AND b.status IN ('in_progress','in_review')
 AND json_extract(d.binding_json,'$.snapshot') IS NULL
 AND t.kind='task' AND t.parent_id=b.parent_id AND t.status NOT IN ('done','cancelled')
 ON CONFLICT(issue_id) DO NOTHING`, eventID, blocker, target)
	return err
}

// A discovered blocker owes its exception to the link Event and the approval
// then in force. Derived alongside that Event, the snapshot cannot grow with
// later edits, be renewed by re-linking, or disappear when the target closes.
func projectEpicBlockerExceptions(tx *sql.Tx, event Event) error {
	if event.EventType != "link.added" {
		return nil
	}
	installed, err := planProjectionInstalled(tx)
	if err != nil || !installed {
		return err
	}
	for _, e := range event.Effects {
		if e.Table != "links" || e.Op != "insert" || e.PK["from_type"] != "issue" || e.PK["to_type"] != "issue" {
			continue
		}
		blocker, fromOK := e.PK["from_id"].(string)
		target, toOK := e.PK["to_id"].(string)
		if !fromOK || !toOK {
			return fmt.Errorf("blocker link requires issue IDs")
		}
		switch e.PK["relation"] {
		case "blocks":
		case "blocked_by":
			blocker, target = target, blocker
		default:
			continue
		}
		if err := recordEpicBlocker(tx, event.EventID, blocker, target); err != nil {
			return fmt.Errorf("project blocker exception: %w", err)
		}
	}
	return nil
}

func recordEpicBlocker(tx *sql.Tx, eventID, blocker, target string) error {
	var epic string
	err := tx.QueryRow(`SELECT t.parent_id FROM issues b LEFT JOIN issues p ON p.id=b.parent_id
 JOIN issue_creators c ON c.issue_id=b.id
 JOIN issues t ON t.id=? AND t.kind='task' AND t.status NOT IN ('done','cancelled')
 JOIN issues epic ON epic.id=t.parent_id AND epic.kind='epic' AND epic.status NOT IN ('done','cancelled')
 WHERE b.id=? AND b.kind IN ('task','subtask') AND c.actor LIKE 'agent:%'
 AND t.parent_id=CASE WHEN b.kind='subtask' THEN p.parent_id ELSE b.parent_id END`, target, blocker).Scan(&epic)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	a, err := epicplan.LatestApproval(tx, epic)
	if err != nil || a.ID == "" {
		return err
	}
	if a.Binding.Snapshot == nil {
		return recordLegacyBlockerContinuation(tx, eventID, blocker, "")
	}
	if a.Binding.Snapshot.Task(blocker) != nil {
		return nil
	}
	var candidate bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM epic_blocker_exceptions WHERE decision_id=? AND issue_id=? AND target_id IS NULL)`, a.ID, blocker).Scan(&candidate); err != nil || !candidate {
		return err
	}
	b, err := epicplan.FullBinding(tx, epic)
	if err != nil {
		return err
	}
	task := b.Snapshot.Task(blocker)
	if task == nil {
		return fmt.Errorf("blocker %s missing from its plan", blocker)
	}
	if a.Binding.Snapshot.Documents != nil {
		var path string
		if err := tx.QueryRow(`SELECT coalesce(spec_md_path,'') FROM issues WHERE id=?`, blocker).Scan(&path); err != nil {
			return err
		}
		task.BriefPath = &path
	}
	raw, err := json.Marshal(task)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE epic_blocker_exceptions SET target_id=?,link_event_id=?,plan_json=?
 WHERE issue_id=? AND decision_id=? AND target_id IS NULL`, target, eventID, string(raw), blocker, a.ID)
	return err
}
