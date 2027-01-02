package journal

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/validation"
)

const EpicRepairFamily = "epic.update-repair-created"
const EpicLandingFixFamily = "epic.landing-fix-created"

func EpicRepairEventFamily(r epicrun.Repair) string {
	if r.LandingFix != nil {
		return EpicLandingFixFamily
	}
	return EpicRepairFamily
}

func EpicRepairEffects(r epicrun.Repair) ([]Effect, error) {
	raw, err := MarshalCanonicalJSON(r)
	if err != nil {
		return nil, err
	}
	task := Effect{Op: "insert", Table: "issues", PK: map[string]any{"id": r.RepairID}, Values: map[string]any{
		"kind": "task", "title": r.Title(), "workflow_id": "task-default", "status": "todo", "revision": 1,
		"owner_role": "developer", "lane": "assured", "created_at": r.At, "updated_at": r.At,
	}}
	criterionText := fmt.Sprintf("Bring main %s into epic base %s. %s. Resolve only the edits the update needs and describe the resolution and rollback in the hand-off report.", r.Main.Commit, r.Base, r.Reason)
	if r.LandingFix != nil {
		criterionText = fmt.Sprintf("Fix the whole epic at %s. %s. Address the recorded problem and describe the resolution and rollback in the hand-off report.", r.Base, r.Reason)
	}
	text, err := validation.NormalizeText("acceptance criterion text", criterionText, 4096)
	if err != nil {
		return nil, err
	}
	criterion := Effect{Op: "insert", Table: "acceptance_criteria", PK: map[string]any{"id": r.RepairID + "-ac"}, Values: map[string]any{
		"issue_id": r.RepairID, "ordinal": 1, "text": text,
	}}
	record := Effect{Op: "insert", Table: "epic_run_repairs", PK: map[string]any{"id": r.RepairID},
		Values: map[string]any{"epic_run_id": r.RunID, "record_json": string(raw)}}
	return []Effect{task, criterion, record}, nil
}

func validateEpicRepair(tx *sql.Tx, event Event) error {
	if event.CommandName != event.EventType || event.Idempotency != nil || event.Repository != nil ||
		event.Aggregate.Sequence != 1 || len(event.Effects) != 3 {
		return fmt.Errorf("invalid epic update repair event envelope")
	}
	var r epicrun.Repair
	if err := decodeCheckJSON(event.Effects[2].Values["record_json"], &r); err != nil {
		return err
	}
	if event.EventType != EpicRepairEventFamily(r) || r.RepairID != event.Aggregate.ID || r.Actor != event.ActorV2.ActorType+":"+event.ActorV2.ActorID ||
		r.At != event.OccurredAt.UTC().Format(time.RFC3339) {
		return fmt.Errorf("epic update repair differs from event")
	}
	expected, err := EpicRepairEffects(r)
	if err != nil {
		return err
	}
	for i, want := range expected {
		got := event.Effects[i]
		if got.Table != want.Table || got.Op != want.Op || !matchingMergeFields(got.PK, want.PK) ||
			!matchingMergeFields(got.Values, want.Values) || len(got.Preconditions) != 0 || len(got.Prior) != 0 {
			return fmt.Errorf("epic update repair must create only its own Assured work item")
		}
	}
	if err := epicmerge.AdmitRepair(tx, r); err != nil {
		return err
	}
	if r.LandingFix != nil && r.LandingFix.ReviewID != "" {
		_, err := epicreview.FixReview(tx, r.LandingBinding(), r.LandingFix.ReviewID)
		return err
	}
	return nil
}

// Run repairs have immutable scope. The ordinary task lifecycle may build,
// check, review and return them, but issue editing cannot turn them into
// planned or ordinary work, or change their criteria.
func refuseRepairEdit(q *sql.Tx, event Event) error {
	if !event.IsV2() {
		return nil
	}
	var subjects []string
	switch event.EventType {
	case "issue.updated", "issue.moved", "issue.ac-added", "issue.transitioned":
		subjects = append(subjects, event.Aggregate.ID)
	case "issue.created":
		if len(event.Effects) > 0 {
			parent, _ := event.Effects[0].Values["parent_id"].(string)
			subjects = append(subjects, parent)
		}
	case "link.added", "link.removed":
		if len(event.Effects) > 0 {
			key := event.Effects[0].PK
			if key["relation"] == "blocks" || key["relation"] == "blocked_by" {
				from, _ := key["from_id"].(string)
				to, _ := key["to_id"].(string)
				subjects = append(subjects, from, to)
			}
		}
	}
	for _, subject := range subjects {
		if subject == "" {
			continue
		}
		r, err := epicrun.ReadRepair(q, subject)
		if err != nil {
			return err
		}
		if r != nil {
			// Withdrawal revokes the run's permission permanently. Allow
			// a person to cancel its abandoned work through the ordinary
			// transition gates, keeping its original repair and run receipts.
			if event.EventType == "issue.transitioned" && event.ActorV2.ActorType == "human" &&
				len(event.Effects) > 0 && event.Effects[0].Values["status"] == "cancelled" {
				withdrawal, err := epicrun.ReadWithdrawal(q, r.RunID)
				if err != nil {
					return err
				}
				if withdrawal != nil {
					continue
				}
			}
			return fmt.Errorf("run repair %s belongs to epic run %s; withdraw or reconcile the run", r.RepairID, r.RunID)
		}
	}
	return nil
}
