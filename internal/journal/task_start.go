package journal

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
)

// ValidateTaskStartResult checks every field consumed by the start renderer,
// including when an original result is read back without replaying its Event.
func ValidateTaskStartResult(raw string) error {
	return validateTaskWorkResult(raw, "in_progress", false)
}

func validateTaskWorkResult(raw, status string, claim bool) error {
	var stored struct {
		Fields     map[string]any `json:"fields"`
		OccurredAt string         `json:"occurred_at"`
	}
	if err := unmarshalCurrentJSON(raw, &stored); err != nil {
		return fmt.Errorf("decode task start result: %w", err)
	}
	lane, present := stored.Fields["lane"]
	laneAllowed := validTaskLane(lane) || claim && lane == nil
	if stored.Fields["status"] != status || !present || !laneAllowed {
		return fmt.Errorf("invalid task start result: requires task_id, hold_id, %s status and a planned lane", status)
	}
	for _, field := range []string{"task_id", "hold_id"} {
		value, ok := stored.Fields[field].(string)
		if !ok || strings.TrimSpace(value) == "" {
			return fmt.Errorf("invalid task start result: %s must be a nonempty string", field)
		}
	}
	count := 4
	if value, ok := stored.Fields["target"]; ok {
		if !validTaskTargetFields(value) {
			return fmt.Errorf("invalid task start result: invalid epic target")
		}
		count++
	}
	if value, ok := stored.Fields["approved_brief"]; ok {
		var brief epicplan.ApprovedBrief
		if decodeCheckJSON(epicChangeJSON(value), &brief) != nil || !brief.Valid() {
			return fmt.Errorf("invalid task start result: invalid approved brief")
		}
		count++
	}
	if len(stored.Fields) != count {
		return fmt.Errorf("invalid task start result fields")
	}
	if _, err := time.Parse(time.RFC3339, stored.OccurredAt); err != nil {
		return fmt.Errorf("invalid task start result time: %w", err)
	}
	return nil
}

// The CLI renders target fields by their literal JSON keys. Struct decoding
// alone would also accept case aliases that the text renderer cannot use.
func validTaskTargetFields(value any) bool {
	fields, ok := value.(map[string]any)
	if !ok || !currentKeys(fields, "run_id branch") {
		return false
	}
	runID, runOK := fields["run_id"].(string)
	branch, branchOK := fields["branch"].(string)
	return runOK && branchOK && (epicrecord.TaskTarget{RunID: runID, Branch: branch}).Valid()
}

func validateTaskStart(tx *sql.Tx, event Event, historical bool) error {
	if event.EventType != "task.started" && event.EventType != "task.run-bound" {
		return nil
	}
	claim := event.EventType == "task.run-bound"
	command := "task.start"
	if claim {
		command = "next.claim"
	}
	if event.CommandName != command || event.Repository != nil || event.ActorV2.ActorType != "agent" && event.ActorV2.ActorType != "human" {
		return fmt.Errorf("task start requires a work actor and its command, without a repository base")
	}
	if err := validateCurrentIdempotency(event); err != nil {
		return err
	}
	var stored struct {
		Fields     map[string]any `json:"fields"`
		OccurredAt string         `json:"occurred_at"`
	}
	last := event.Effects[len(event.Effects)-1]
	raw, ok := last.Values["result_json"].(string)
	if !ok {
		return fmt.Errorf("invalid task start result")
	}
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return fmt.Errorf("decode task start result: %w", err)
	}
	var parent sql.NullString
	var lane *string
	var kind, status string
	if err := tx.QueryRow(`SELECT kind,status,lane,parent_id FROM issues WHERE id=?`, event.Aggregate.ID).Scan(&kind, &status, &lane, &parent); err != nil {
		return fmt.Errorf("read starting task: %w", err)
	}
	// Takeover preserves in_review and can resume under a builder hold.
	// Only a claim receipt can bind that state; start still moves todo.
	validStatus := status == "todo" || status == "in_progress" || claim && status == "in_review"
	if kind != "task" || !validStatus || stored.Fields["task_id"] != event.Aggregate.ID || !currentValuesEqual(stored.Fields["lane"], lane) || stored.OccurredAt != event.OccurredAt.UTC().Format(time.RFC3339) {
		return fmt.Errorf("task start result differs from planned task")
	}
	expectedStatus := "in_progress"
	if claim {
		expectedStatus = status
	}
	if err := validateTaskWorkResult(raw, expectedStatus, claim); err != nil {
		return err
	}
	var task, actor, since, expires string
	var ended sql.NullString
	if err := tx.QueryRow(`SELECT task_id,actor,since,expires_at,ended_at FROM holds WHERE id=?`, stored.Fields["hold_id"]).Scan(&task, &actor, &since, &expires, &ended); err != nil {
		return fmt.Errorf("read starting hold: %w", err)
	}
	stamp := event.OccurredAt.UTC().Format(time.RFC3339)
	if task != event.Aggregate.ID || actor != event.ActorV2.ActorType+":"+event.ActorV2.ActorID || ended.Valid || stamp < since || stamp >= expires {
		return fmt.Errorf("task start requires its actor's current hold")
	}
	var target *epicrecord.TaskTarget
	if err := json.Unmarshal([]byte(epicChangeJSON(stored.Fields["target"])), &target); err != nil {
		return err
	}
	run, err := epicrun.ValidateTaskTarget(tx, event.Aggregate.ID, target, historical && !claim)
	if err != nil {
		return err
	}
	if claim || status == "in_progress" {
		if run == nil || len(event.Effects) != 1 || stored.Fields["approved_brief"] != nil {
			return fmt.Errorf("task run binding requires an epic run without changing the task or its approved brief")
		}
		bound, err := run.HasTaskReceipt(tx, event.Aggregate.ID)
		if err != nil {
			return err
		}
		if bound {
			return fmt.Errorf("task is already bound to its epic run")
		}
		return nil
	}
	ids := []string{event.Aggregate.ID}
	var brief *epicplan.ApprovedBrief
	if parent.Valid {
		var a epicplan.Approval
		if run != nil {
			a = epicplan.Approval{ID: run.ApprovalID, Binding: run.Plan}
		} else {
			a, err = epicplan.LatestApproval(tx, parent.String)
			if err != nil {
				return err
			}
		}
		if run == nil && a.Binding.Snapshot != nil {
			current, err := epicplan.Current(tx, parent.String)
			if err != nil {
				return err
			}
			if current.State != "current" {
				return fmt.Errorf("task start requires current epic plan approval")
			}
		}
		if a.Binding.Snapshot != nil && (a.Binding.Snapshot.Documents != nil || stored.Fields["approved_brief"] != nil) {
			brief, err = epicplan.BriefForStart(tx, event.Aggregate.ID, a)
			if err != nil {
				return err
			}
		}
		var parentState string
		if err := tx.QueryRow(`SELECT status FROM issues WHERE id=? AND kind='epic'`, parent.String).Scan(&parentState); err != nil {
			return err
		}
		if parentState == "todo" {
			ids = append(ids, parent.String)
		}
	}
	var recorded *epicplan.ApprovedBrief
	if err := json.Unmarshal([]byte(epicChangeJSON(stored.Fields["approved_brief"])), &recorded); err != nil {
		return err
	}
	if !reflect.DeepEqual(recorded, brief) {
		return fmt.Errorf("task start approved brief differs from epic approval")
	}
	if len(event.Effects) != len(ids)+1 {
		return fmt.Errorf("task start must move exactly its task and unstarted epic")
	}
	for i, id := range ids {
		effect := event.Effects[i]
		var revision int
		if err := tx.QueryRow(`SELECT revision FROM issues WHERE id=?`, id).Scan(&revision); err != nil {
			return err
		}
		if effect.Table != "issues" || effect.Op != "update" || !currentKeys(effect.PK, "id") || effect.PK["id"] != id || !currentKeys(effect.Values, "status revision updated_at") || !currentKeys(effect.Preconditions, "status revision") || len(effect.Prior) != 0 || effect.Values["status"] != "in_progress" || effect.Values["updated_at"] != stamp || !currentValuesEqual(effect.Values["revision"], revision+1) || effect.Preconditions["status"] != "todo" || !currentValuesEqual(effect.Preconditions["revision"], revision) {
			return fmt.Errorf("invalid task or epic start Effect")
		}
	}
	return nil
}
