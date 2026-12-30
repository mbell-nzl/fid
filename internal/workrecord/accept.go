// Package workrecord reads task-bound person decisions and creation attribution.
package workrecord

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
)

type Queryer interface {
	Query(string, ...any) (*sql.Rows, error)
}

type Acceptance struct {
	DecisionID string
	// Changes names criteria changed after this decision while the task
	// remains unstarted. Started work retains its acceptance.
	Changes []string
	// ChangedBeforeStart retains evidence of a lapse even after starting.
	ChangedBeforeStart bool
}

// SingleAcceptance reads the latest explicit decision in journal order.
func SingleAcceptance(conn Queryer, task string) (Acceptance, error) {
	rows, err := conn.Query(`SELECT d.id,s.category,ch.criterion_id,ch.criterion_text FROM person_decisions d
 JOIN issues i ON i.id=d.subject_id
 JOIN workflow_states s ON s.workflow_id=i.workflow_id AND s.state=i.status
 LEFT JOIN issue_creators c ON c.issue_id=i.id
 LEFT JOIN projection_acceptance_changes ch ON ch.decision_id=d.id AND c.actor LIKE 'agent:%'
 WHERE d.id=(SELECT id FROM person_decisions WHERE kind='accept' AND subject_id=? ORDER BY rowid DESC LIMIT 1)
 ORDER BY ch.criterion_id`, task)
	if err != nil {
		return Acceptance{}, fmt.Errorf("read task acceptance: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var acceptance Acceptance
	for rows.Next() {
		var id, text sql.NullString
		var category string
		if err := rows.Scan(&acceptance.DecisionID, &category, &id, &text); err != nil {
			return Acceptance{}, err
		}
		if id.Valid {
			acceptance.ChangedBeforeStart = true
			if category == "unstarted" {
				acceptance.Changes = append(acceptance.Changes, id.String+" "+text.String)
			}
		}
	}
	return acceptance, rows.Err()
}

// StartedEpicAcceptance reads the approval from the actual first start. A
// historical start may have had no signed approval, or only an ordinary
// blocker exception; neither establishes renewal of a single acceptance.
func StartedEpicAcceptance(conn epicplan.Queryer, task string) (string, error) {
	brief, err := epicplan.StartedBrief(conn, task)
	if err != nil || brief == nil {
		return "", err
	}
	var raw string
	err = conn.QueryRow(`SELECT binding_json FROM person_decisions WHERE kind='approve-epic' AND id=?`, brief.ApprovalID).Scan(&raw)
	if err == sql.ErrNoRows {
		// A run's start receipt was validated against signed task membership.
		return brief.ApprovalID, nil
	}
	if err != nil {
		return "", err
	}
	var binding epicplan.Binding
	if err := json.Unmarshal([]byte(raw), &binding); err != nil {
		return "", fmt.Errorf("read started acceptance: %w", err)
	}
	if binding.Snapshot != nil && binding.Snapshot.Task(task) != nil {
		return brief.ApprovalID, nil
	}
	return "", nil
}

// CurrentEpicAcceptance returns the approval covering a task or subtask's
// signed plan. A blocker exception or historical validation-only approval
// cannot renew a lapsed single acceptance.
func CurrentEpicAcceptance(conn epicplan.Queryer, task string, roots ...string) (string, error) {
	var epic string
	err := conn.QueryRow(`SELECT coalesce(CASE WHEN i.kind='subtask' THEN p.parent_id ELSE i.parent_id END,'')
 FROM issues i LEFT JOIN issues p ON p.id=i.parent_id WHERE i.id=?`, task).Scan(&epic)
	if err != nil {
		return "", err
	}
	a, err := currentEpicApproval(conn, epic, roots...)
	if err != nil {
		return "", err
	}
	if id := SignedAcceptance(a, task); id != "" {
		return id, nil
	}
	// Pre-approval covers every signed member, including subtasks. Build
	// targeting remains task-only. Without a live enabled run, ordinary
	// approval or individual acceptance is required.
	if epic == "" || len(roots) == 0 || roots[0] == "" || epicrun.RequireEnabled() != nil {
		return "", nil
	}
	run, err := epicrun.Open(conn)
	if err != nil || run == nil || run.EpicID != epic {
		return "", err
	}
	view, err := epicrun.Current(conn, roots[0], epic)
	if err != nil || view == nil || view.State != "current" {
		return "", err
	}
	approved := epicrun.Approved(view.Run, view.Reapprovals)
	return SignedAcceptance(epicplan.Approval{ID: approved.ApprovalID, State: view.State, Binding: approved.Plan}, task), nil
}

func currentEpicApproval(conn Queryer, epic string, roots ...string) (epicplan.Approval, error) {
	if epic == "" {
		return epicplan.Approval{}, nil
	}
	return epicplan.Current(conn, epic, roots...)
}

// SignedAcceptance establishes that a signed member's criteria still match the plan.
// Membership must come from the decision itself, before blocker exceptions.
func SignedAcceptance(a epicplan.Approval, task string) string {
	if a.State == "current" && a.Binding.Snapshot != nil && a.Binding.Snapshot.Task(task) != nil {
		return a.ID
	}
	return ""
}

// LapsedCriteria reports changes after single acceptance that still need a
// person's decision. A current signed epic plan can cover those criteria.
func LapsedCriteria(conn epicplan.Queryer, task string, roots ...string) ([]string, error) {
	a, err := SingleAcceptance(conn, task)
	if err != nil || len(a.Changes) == 0 {
		return nil, err
	}
	epicDecision, err := CurrentEpicAcceptance(conn, task, roots...)
	if epicDecision != "" || err != nil {
		return nil, err
	}
	return a.Changes, nil
}

type AcceptanceNeed struct {
	Actor   string
	Changes []string
}

// Unaccepted includes open agent-created tasks and subtasks awaiting acceptance.
// Work already merged into a pre-approved epic passed that run's acceptance gate.
// Creation attribution is derived from canonical Events.
func Unaccepted(conn Queryer, roots ...string) (map[string]string, error) {
	needs, err := NeedsAcceptance(conn, roots...)
	if err != nil {
		return nil, err
	}
	result := make(map[string]string, len(needs))
	for id, need := range needs {
		result[id] = need.Actor
	}
	return result, nil
}

// NeedsAcceptance also names any criteria that lapsed a single acceptance.
func NeedsAcceptance(conn Queryer, roots ...string) (map[string]AcceptanceNeed, error) {
	rows, err := conn.Query(`SELECT i.id,c.actor,coalesce(CASE WHEN i.kind='subtask' THEN p.parent_id ELSE i.parent_id END,''),ch.criterion_id,ch.criterion_text
 FROM issues i JOIN issue_creators c ON c.issue_id=i.id
 JOIN workflow_states s ON s.workflow_id=i.workflow_id AND s.state=i.status
 LEFT JOIN issues p ON p.id=i.parent_id
 LEFT JOIN person_decisions d ON d.id=(SELECT id FROM person_decisions WHERE kind='accept' AND subject_id=i.id ORDER BY rowid DESC LIMIT 1)
 LEFT JOIN projection_acceptance_changes ch ON ch.decision_id=d.id AND s.category='unstarted'
 WHERE i.kind IN ('task','subtask') AND s.category NOT IN ('completed','cancelled') AND NOT (i.kind='task' AND i.status='in_epic') AND c.actor LIKE 'agent:%'
 AND ((d.id IS NULL AND NOT EXISTS(SELECT 1 FROM epic_plan_acceptances a WHERE a.issue_id=i.id)) OR ch.criterion_id IS NOT NULL)
 ORDER BY i.id,ch.criterion_id`)
	if err != nil {
		return nil, fmt.Errorf("read unaccepted work: %w", err)
	}
	defer func() { _ = rows.Close() }()
	result := map[string]AcceptanceNeed{}
	epics := map[string]string{}
	for rows.Next() {
		var id, actor, epic string
		var criterion, text sql.NullString
		if err := rows.Scan(&id, &actor, &epic, &criterion, &text); err != nil {
			return nil, err
		}
		need := result[id]
		need.Actor = actor
		if criterion.Valid {
			need.Changes = append(need.Changes, criterion.String+" "+text.String)
			epics[id] = epic
		}
		result[id] = need
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	current := map[string]epicplan.Approval{}
	for id, epic := range epics {
		approval, found := current[epic]
		if !found {
			approval, err = currentEpicApproval(conn, epic, roots...)
			if err != nil {
				return nil, err
			}
			current[epic] = approval
		}
		if SignedAcceptance(approval, id) != "" {
			delete(result, id)
		}
	}
	exceptions, err := epicplan.BlockerExceptions(conn, roots...)
	if err != nil {
		return nil, err
	}
	for id, allowed := range exceptions {
		if allowed && len(result[id].Changes) == 0 {
			delete(result, id)
		}
	}
	return result, nil
}
