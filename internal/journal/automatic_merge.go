package journal

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergeready"
	"github.com/mbell-nzl/fid/internal/mergerecord"
)

func validateAutomaticMerge(tx *sql.Tx, e Event) error {
	if e.Repository != nil || e.Idempotency != nil || e.Aggregate.Sequence != 1 || len(e.Effects) != 1 {
		return fmt.Errorf("invalid automatic merge envelope")
	}
	effect := e.Effects[0]
	if err := validateCurrentEffect(e, effect); err != nil {
		return err
	}
	if effect.PK["id"] != e.Aggregate.ID {
		return fmt.Errorf("automatic merge identity differs")
	}
	at := e.OccurredAt.UTC().Format(time.RFC3339)
	actor := e.ActorV2.ActorType + ":" + e.ActorV2.ActorID
	if e.EventType == "merge.automatic-cleared" {
		if e.CommandName != "merge.clear" || effect.Values["actor"] != actor || effect.Values["at"] != at {
			return fmt.Errorf("automatic merge clear differs from Event")
		}
		reason, _ := effect.Values["reason"].(string)
		stop, err := mergerecord.ActiveStop(tx)
		if err != nil {
			return err
		}
		if strings.TrimSpace(reason) == "" || stop == "" || effect.Values["stop_id"] != stop {
			return fmt.Errorf("clear requires the active stop and a reason")
		}
		return nil
	}
	if e.EventType == "merge.automatic-finished" {
		return validateMergeOutcome(tx, e, effect, actor, at)
	}
	var r mergerecord.Intent
	if err := decodeCheckJSON(effect.Values["record_json"], &r); err != nil {
		return err
	}
	if err := validateOptionalMergeString(effect.Values["record_json"].(string), "attempt_key"); err != nil {
		return err
	}
	if e.CommandName != "merge.record" || r.ID != e.Aggregate.ID || r.Actor != actor || r.At != at || effect.Values["task_id"] != r.TaskID || effect.Values["handoff_id"] != r.HandoffID || effect.Values["head"] != r.Head {
		return fmt.Errorf("automatic merge record differs from Event")
	}
	if r.AttemptKey != "" {
		if !mergerecord.ValidAttemptKey(r.AttemptKey) {
			return fmt.Errorf("invalid merge attempt key")
		}
		var installed int
		if err := tx.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='automatic_merge_outcomes'`).Scan(&installed); err != nil {
			return err
		}
		if installed == 0 {
			return fmt.Errorf("merge attempts require outcome storage")
		}
	}
	if err := epicrun.RefuseOrdinary(tx, r.TaskID); err != nil {
		return err
	}
	if err := r.Policy.ValidateRecorded(); err != nil {
		return err
	}
	if !strings.HasPrefix(r.SourceRef, "origin/") || len(r.SourceRef) <= 7 || !policyCommitPattern.MatchString(r.DefaultCommit) || r.Binding.Algorithm != fingerprint.Algorithm || !currentLowerHex(r.Binding.Fingerprint, 64) {
		return fmt.Errorf("invalid automatic merge fingerprint")
	}
	ready, err := mergeready.Recorded(tx, r)
	if err != nil {
		return err
	}
	var head, base string
	if err := tx.QueryRow(`SELECT json_extract(record_json,'$.head'),json_extract(record_json,'$.base') FROM handoffs WHERE id=? AND task_id=?`, r.HandoffID, r.TaskID).Scan(&head, &base); err != nil {
		return err
	}
	var latest string
	if err := tx.QueryRow(`SELECT id FROM handoffs WHERE task_id=? ORDER BY rowid DESC LIMIT 1`, r.TaskID).Scan(&latest); err != nil {
		return err
	}
	if ready == nil || !ready.Ready || ready.Head != r.Head || latest != r.HandoffID || head != r.Head || r.Binding.Head != head || r.Binding.Base != base {
		return fmt.Errorf("automatic merge requires readiness for the latest hand-off at this head")
	}
	return nil
}

// CI and merge facts derive the project stop in the same transaction as the
// result. Old schemas intentionally lack this table during archive validation.
func projectAutomaticMergeStop(tx *sql.Tx, e Event) error {
	if e.EventType != "ci.result-recorded" {
		return nil
	}
	var installed int
	if err := tx.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='automatic_merge_stops'`).Scan(&installed); err != nil || installed == 0 {
		return err
	}
	for _, effect := range e.Effects {
		var r mergerecord.CIResult
		if err := decodeCheckJSON(effect.Values["record_json"], &r); err != nil {
			return err
		}
		// Use completion's existing definition of red default-branch CI.
		ci := github.EvaluateCI(r.HeadSHA, []github.WorkflowRun{{ID: r.RunID, Attempt: r.Attempt, WorkflowID: r.WorkflowID, HeadSHA: r.HeadSHA, Event: r.Event, Status: r.Status, Conclusion: r.Conclusion}})
		if ci.Verdict != github.NotGreen {
			continue
		}
		var raw string
		if err := tx.QueryRow(`SELECT record_json FROM merge_observations WHERE id=?`, r.MergeID).Scan(&raw); err != nil {
			return err
		}
		var m mergerecord.Merge
		if err := decodeCheckJSON(raw, &m); err != nil {
			return err
		}
		m, err := mergerecord.ResolveAttribution(tx, m)
		if err != nil {
			return err
		}
		if m.Automatic || m.Attribution == mergerecord.Unclear {
			if _, err := tx.Exec(`INSERT INTO automatic_merge_stops(ci_id,merge_id) VALUES(?,?)`, r.ID, r.MergeID); err != nil {
				return err
			}
		}
	}
	return nil
}
