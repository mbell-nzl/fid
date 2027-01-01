package journal

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicreview"
)

const EpicLandingReviewFamily = "epic.landing-review-recorded"
const EpicLandingReviewAnswerFamily = "epic.landing-review-answered"

func EpicLandingReviewEffect(r epicreview.Record) (Effect, error) {
	raw, err := MarshalCanonicalJSON(r)
	if err != nil {
		return Effect{}, err
	}
	return Effect{Op: "insert", Table: "epic_landing_reviews", PK: map[string]any{"id": r.ID},
		Values: map[string]any{"epic_run_id": r.Binding.RunID, "approval_id": r.Binding.ApprovalID, "head": r.Binding.Head, "kind": r.Kind, "record_json": string(raw)}}, nil
}

// EpicLandingReviewAnswerEffect is for the landing decision writer. Answer
// receipts reveal the recorded judge and confer no merge permission.
func EpicLandingReviewAnswerEffect(a epicreview.Answer) (Effect, error) {
	raw, err := MarshalCanonicalJSON(a)
	if err != nil {
		return Effect{}, err
	}
	return Effect{Op: "insert", Table: "epic_landing_review_answers", PK: map[string]any{"judge_id": a.JudgeID}, Values: map[string]any{"record_json": string(raw)}}, nil
}

func validateEpicLandingReview(tx *sql.Tx, event Event) error {
	if event.CommandName != event.EventType || event.Idempotency != nil || event.Repository != nil || event.Aggregate.Sequence != 1 || len(event.Effects) != 1 {
		return fmt.Errorf("invalid epic landing review event envelope")
	}
	actor := event.ActorV2.ActorType + ":" + event.ActorV2.ActorID
	at := event.OccurredAt.UTC().Format(time.RFC3339)
	e := event.Effects[0]
	if err := validateCurrentEffect(event, e); err != nil {
		return err
	}
	if event.EventType == EpicLandingReviewAnswerFamily {
		var a epicreview.Answer
		if err := decodeCheckJSON(e.Values["record_json"], &a); err != nil {
			return err
		}
		if a.JudgeID != event.Aggregate.ID || a.JudgeID != e.PK["judge_id"] || a.Actor != actor || a.At != at {
			return fmt.Errorf("epic landing review answer differs from event")
		}
		return epicreview.AdmitAnswer(tx, a)
	}
	var r epicreview.Record
	if err := decodeCheckJSON(e.Values["record_json"], &r); err != nil {
		return err
	}
	if r.ID != event.Aggregate.ID || r.ID != e.PK["id"] || r.RecordedBy != actor || r.At != at ||
		r.Binding.RunID != e.Values["epic_run_id"] || r.Binding.ApprovalID != e.Values["approval_id"] || r.Binding.Head != e.Values["head"] || r.Kind != e.Values["kind"] {
		return fmt.Errorf("epic landing review differs from event")
	}
	if err := epicreview.Admit(tx, r); err != nil {
		return err
	}
	return epiclanding.AdmitReviewEvidence(tx, r)
}
