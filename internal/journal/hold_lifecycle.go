package journal

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/modelid"
)

// All import and replay paths reach this validator before applying Effects.
// Legacy hold.taken records remain valid without the new optional columns.
func validateHoldLifecycle(tx *sql.Tx, event Event) error {
	var installed int
	if err := tx.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='person_decisions' AND type='table'`).Scan(&installed); err != nil {
		return err
	}
	if installed == 0 {
		return nil
	}
	commands := map[string]string{"hold.heartbeat": "hold.heartbeat", "hold.parked": "hold.park", "hold.waiting": "hold.park", "task.answered": "task.answer", "task.taken-over": "task.takeover"}
	if command := commands[event.EventType]; command != "" && command != event.CommandName {
		return fmt.Errorf("hold lifecycle command differs from family")
	}
	if err := validateQuestions(tx, event); err != nil {
		return err
	}
	decisions, inserts, updates := 0, 0, 0
	for _, effect := range event.Effects {
		if effect.Table == "idempotency_results" && commands[event.EventType] != "" {
			if err := validateCurrentEffect(event, effect); err != nil {
				return err
			}
		}
		if effect.Table == "person_decisions" {
			decisions++
			if err := validatePersonDecision(tx, event, effect); err != nil {
				return err
			}
		}
		if effect.Table != "holds" {
			continue
		}
		switch effect.Op {
		case "insert":
			inserts++
			if err := validateBuildReviewReservation(tx, effect, event.OccurredAt); err != nil {
				return err
			}
			if model, exists := effect.Values["model"]; exists && model != "" {
				if text, ok := model.(string); !ok || !modelid.Valid(text) {
					return fmt.Errorf("invalid build model")
				}
			}
			if _, modern := effect.Values["last_heartbeat_at"]; modern || event.EventType == "task.taken-over" {
				if err := validateNewHold(event, effect); err != nil {
					return err
				}
			}
			if event.EventType == "hold.taken" && effect.PK["id"] != event.Aggregate.ID {
				return fmt.Errorf("hold identity differs from aggregate")
			}
			if event.EventType == "task.taken-over" && effect.Values["task_id"] != event.Aggregate.ID {
				return fmt.Errorf("takeover hold differs from task")
			}
		case "update":
			updates++
			if err := validateHoldUpdate(tx, event, effect); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported hold Effect")
		}
	}
	if commands[event.EventType] != "" && event.Idempotency != nil {
		if err := validateCurrentIdempotency(event); err != nil {
			return err
		}
	}
	switch event.EventType {
	case "hold.heartbeat":
		if updates != 1 || len(event.Effects) != 1 || inserts != 0 || event.Idempotency != nil {
			return fmt.Errorf("heartbeat requires exactly one hold update")
		}
	case "hold.parked", "hold.waiting":
		if updates != 1 || inserts != 0 || event.Idempotency == nil {
			return fmt.Errorf("park requires one ended hold and retry key")
		}
	case "task.answered":
		if decisions != 1 || inserts != 0 || updates != 0 {
			return fmt.Errorf("answer requires one decision and no hold change")
		}
	case "task.taken-over":
		if decisions != 1 || inserts != 1 {
			return fmt.Errorf("takeover requires one decision and one new hold")
		}
		return validateTakeover(tx, event)
	}
	return nil
}

func validatePersonDecision(tx *sql.Tx, event Event, effect Effect) error {
	if err := validateCurrentEffect(event, effect); err != nil {
		return err
	}
	delegated := event.EventType == "task.answered" && event.ActorV2.ActorType == "agent"
	keys := "kind actor subject_type subject_id reason binding_id decided_at"
	if delegated {
		keys += " binding_json"
	}
	if effect.Op != "insert" || len(effect.PK) != 1 || !currentKeys(effect.Values, keys) {
		return fmt.Errorf("person's decision requires a complete immutable record")
	}
	kind := ""
	switch event.EventType {
	case "task.taken-over":
		kind = "takeover"
	case "task.answered":
		kind = "answer"
	case "issue.transitioned":
		kind = "cancel"
	default:
		return fmt.Errorf("unrelated person's decision Effect")
	}
	row := effect.Values
	if (!delegated && event.ActorV2.ActorType != "human") || row["actor"] != event.ActorV2.ActorType+":"+event.ActorV2.ActorID || row["kind"] != kind || row["subject_id"] != event.Aggregate.ID || (kind != "answer" && row["binding_id"] != event.Aggregate.ID) || row["decided_at"] != event.OccurredAt.UTC().Format(time.RFC3339) {
		return fmt.Errorf("person's decision actor, subject or time differs from Event")
	}
	if delegated {
		if err := validateDelegatedAnswer(tx, row); err != nil {
			return err
		}
	}
	if reason, ok := row["reason"].(string); !ok || strings.TrimSpace(reason) == "" {
		return fmt.Errorf("person's decision requires a reason")
	}
	var subjectKind string
	if err := tx.QueryRow(`SELECT kind FROM issues WHERE id=?`, event.Aggregate.ID).Scan(&subjectKind); err != nil {
		return err
	}
	if row["subject_type"] != subjectKind || (subjectKind != "task" && subjectKind != "epic") {
		return fmt.Errorf("person's decision has wrong subject kind")
	}
	if kind == "cancel" {
		cancelled := false
		for _, change := range event.Effects {
			if change.Table == "issues" {
				var category string
				err := tx.QueryRow(`SELECT s.category FROM issues i JOIN workflow_states s ON s.workflow_id=i.workflow_id AND s.state=? WHERE i.id=?`, change.Values["status"], event.Aggregate.ID).Scan(&category)
				if err == nil && category == "cancelled" {
					cancelled = true
				}
			}
		}
		if !cancelled {
			return fmt.Errorf("cancel decision requires cancellation")
		}
	}
	return nil
}

func validateHoldUpdate(tx *sql.Tx, event Event, effect Effect) error {
	var actor, task, expiry string
	var ended sql.NullString
	var kept int
	err := tx.QueryRow(`SELECT actor,task_id,expires_at,ended_at,kept FROM holds WHERE id=?`, effect.PK["id"]).Scan(&actor, &task, &expiry, &ended, &kept)
	if err != nil {
		return fmt.Errorf("read changed hold: %w", err)
	}
	waiting, err := taskHasOpenQuestion(tx, task)
	if err != nil {
		return err
	}
	if waiting && (event.EventType == "hold.taken" || (event.EventType == "task.taken-over" && task != event.Aggregate.ID)) {
		return fmt.Errorf("an unanswered task must stay kept until a person answers or takes over")
	}
	if event.EventType == "hold.heartbeat" || event.EventType == "hold.parked" || event.EventType == "hold.waiting" {
		if effect.PK["id"] != event.Aggregate.ID || ended.Valid || actor != event.ActorV2.ActorType+":"+event.ActorV2.ActorID {
			return fmt.Errorf("hold session is not current")
		}
		expires, err := time.Parse(time.RFC3339, expiry)
		if err != nil {
			return err
		}
		if !event.OccurredAt.Before(expires) {
			return fmt.Errorf("hold session expired")
		}
		if event.EventType == "hold.heartbeat" {
			if len(effect.Values) != 2 || effect.Values["last_heartbeat_at"] != event.OccurredAt.UTC().Format(time.RFC3339) || effect.Values["expires_at"] != event.OccurredAt.Add(time.Hour).UTC().Format(time.RFC3339) {
				return fmt.Errorf("invalid heartbeat renewal")
			}
			return nil
		}
		if event.EventType == "hold.waiting" {
			if len(effect.Values) != 3 || effect.Values["end_reason"] != "waiting" || !currentValuesEqual(effect.Values["kept"], true) || effect.Values["ended_at"] != event.OccurredAt.UTC().Format(time.RFC3339) {
				return fmt.Errorf("invalid waiting park")
			}
			return nil
		}
		var category string
		if err := tx.QueryRow(`SELECT s.category FROM issues i JOIN workflow_states s ON s.workflow_id=i.workflow_id AND s.state=i.status WHERE i.id=?`, task).Scan(&category); err != nil {
			return err
		}
		if len(effect.Values) != 4 || effect.Values["end_reason"] != "interrupted" || !currentValuesEqual(effect.Values["kept"], category == "started" || waiting) {
			return fmt.Errorf("invalid interrupted park")
		}
		if reason, ok := effect.Values["park_reason"].(string); !ok || strings.TrimSpace(reason) == "" {
			return fmt.Errorf("park requires a reason")
		}
	} else if ended.Valid {
		if kept != 1 || len(effect.Values) != 1 || !currentValuesEqual(effect.Values["kept"], false) {
			return fmt.Errorf("only a kept reservation can be released")
		}
		// Check the released task, even when the Event claims a different
		// one. A sent merge still owns its review reservation.
		return epicrecord.RequireReconciledTaskMerge(tx, task)
	} else {
		if len(effect.Values) != 2 {
			return fmt.Errorf("hold end changes immutable fields")
		}
		reason, ok := effect.Values["end_reason"].(string)
		if !ok {
			return fmt.Errorf("hold end requires a reason")
		}
		allowed := map[string]string{"hold.taken": "replaced", "task.taken-over": "takeover"}
		if event.EventType == "task.taken-over" && task != event.Aggregate.ID {
			allowed[event.EventType] = "replaced"
		}
		if event.EventType != "issue.transitioned" && reason != allowed[event.EventType] {
			return fmt.Errorf("invalid hold end reason")
		}
	}
	if effect.Values["ended_at"] != event.OccurredAt.UTC().Format(time.RFC3339) {
		return fmt.Errorf("hold end differs from Event time")
	}
	return nil
}

func validateNewHold(event Event, effect Effect) error {
	if err := validateCurrentEffect(event, effect); err != nil {
		return err
	}
	row := effect.Values
	now := event.OccurredAt.UTC().Format(time.RFC3339)
	if row["actor"] != event.ActorV2.ActorType+":"+event.ActorV2.ActorID || row["since"] != now || row["last_heartbeat_at"] != now || row["expires_at"] != event.OccurredAt.Add(time.Hour).UTC().Format(time.RFC3339) || row["ended_at"] != nil || row["end_reason"] != nil || row["park_reason"] != nil || !currentValuesEqual(row["kept"], false) {
		return fmt.Errorf("new hold differs from Event actor or initial times")
	}
	root, ok := row["worktree_root"].(string)
	if !ok || root == "" || row["worktree_id"] != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(root))) {
		return fmt.Errorf("new hold worktree identity differs from path")
	}
	return nil
}

func validateTakeover(tx *sql.Tx, event Event) error {
	var kind, category, state string
	if err := tx.QueryRow(`SELECT i.kind,s.category,i.status FROM issues i JOIN workflow_states s ON s.workflow_id=i.workflow_id AND s.state=i.status WHERE i.id=?`, event.Aggregate.ID).Scan(&kind, &category, &state); err != nil {
		return err
	}
	if state == "in_epic" {
		return fmt.Errorf("task already merged into its epic")
	}
	if kind != "task" || category == "completed" || category == "cancelled" {
		return fmt.Errorf("takeover requires an open task")
	}
	var previous string
	err := tx.QueryRow(`SELECT id FROM holds WHERE task_id=? AND (ended_at IS NULL OR kept=1)`, event.Aggregate.ID).Scan(&previous)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	var destination string
	for _, effect := range event.Effects {
		if effect.Table == "holds" && effect.Op == "insert" {
			destination, _ = effect.Values["worktree_id"].(string)
			replaces := currentEventValue(effect.Values["replaces_hold_id"])
			if previous == "" && replaces != nil || previous != "" && replaces != previous {
				return fmt.Errorf("takeover must link to the task's previous hold")
			}
		}
	}
	return validateTakeoverReleases(tx, event, destination)
}

func validateTakeoverReleases(tx *sql.Tx, event Event, destination string) error {
	for _, effect := range event.Effects {
		if effect.Table != "holds" || effect.Op != "update" {
			continue
		}
		var task, worktree, expiry, category string
		var ended sql.NullString
		var kept bool
		err := tx.QueryRow(`SELECT h.task_id,h.worktree_id,h.expires_at,h.ended_at,h.kept,s.category
			FROM holds h JOIN issues i ON i.id=h.task_id
			JOIN workflow_states s ON s.workflow_id=i.workflow_id AND s.state=i.status WHERE h.id=?`,
			effect.PK["id"]).Scan(&task, &worktree, &expiry, &ended, &kept, &category)
		if err != nil {
			return fmt.Errorf("read takeover release: %w", err)
		}
		if task == event.Aggregate.ID {
			continue
		}
		expires, err := time.Parse(time.RFC3339, expiry)
		if err != nil {
			return err
		}
		// Takeover may clean up only an expired, unreserved hold in its
		// destination worktree, exactly as the writing command does.
		if worktree != destination || ended.Valid || kept || category == "started" || event.OccurredAt.Before(expires) {
			return fmt.Errorf("takeover releases another task's busy or unrelated reservation")
		}
	}
	return nil
}
