package journal

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// ReviewReturnAvailable preserves the same kept reservation and merge/review
// exclusions as a CI return. The planner still has to observe the fingerprint.
func ReviewReturnAvailable(conn reviewrecord.Queryer, h handoffrecord.Record, at time.Time) (bool, error) {
	kept, err := returnableHandoff(conn, h, at)
	var refusal *CIReturnRefusal
	if errors.As(err, &refusal) {
		return false, nil
	}
	return kept, err
}

// ReviewReturnEvent records the relationship of the latest hand-off to the
// earlier CHANGES round whose fingerprint the live planner found unchanged.
// No new review or finding is made. Returning the reservation is atomic.
func ReviewReturnEvent(conn reviewrecord.Queryer, h handoffrecord.Record, roundID, actor string, at time.Time) (Event, error) {
	effects, err := returnReworkEffects(conn, h.TaskID, h.HoldID, at)
	if err != nil {
		return Event{}, err
	}
	kind, name, _ := strings.Cut(actor, ":")
	return Event{EventSchema: EventSchemaV2, EventType: "task.review-returned", CommandName: "next.claim", OccurredAt: at,
		ActorV2:   EventActor{ActorType: kind, ActorID: name, Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"},
		Aggregate: Aggregate{ID: h.ID + ":" + roundID, Type: "review-return", Sequence: 1}, Effects: effects}, nil
}

func validateReviewReturn(tx *sql.Tx, event Event) error {
	if event.CommandName != "next.claim" || event.Aggregate.Sequence != 1 || event.Repository != nil || event.Idempotency != nil || len(event.Effects) != 2 {
		return fmt.Errorf("review return requires next.claim and two atomic Effects")
	}
	task, _ := event.Effects[0].PK["id"].(string)
	h, err := reviewrecord.LatestHandoff(tx, task)
	if err != nil {
		return err
	}
	handoffID, roundID, _ := strings.Cut(event.Aggregate.ID, ":")
	if h.ID != handoffID {
		return fmt.Errorf("review return must name the latest hand-off")
	}
	available, err := ReviewReturnAvailable(tx, h, event.OccurredAt)
	if err != nil {
		return err
	}
	if !available {
		return fmt.Errorf("review return requires the kept hand-off with no review or merge under way")
	}
	if err := requireRecordedRunHandoff(tx, h); err != nil {
		return err
	}
	// The relation to the named round attests the fingerprint observed by
	// next. Older hand-offs may lack their own binding. When one is present,
	// admission verifies agreement without Git objects.
	rounds, err := reviewrecord.Read(tx, task)
	if err != nil {
		return err
	}
	for _, r := range rounds {
		if r.ID != roundID {
			continue
		}
		fp := fingerprint.Result{Algorithm: r.Binding.Algorithm, Fingerprint: r.Binding.Fingerprint, Base: h.Base, Head: h.Head}
		if h.JudgeBinding != nil && *h.JudgeBinding != fp {
			return fmt.Errorf("review return fingerprint differs from the hand-off's recorded binding")
		}
		s, err := doneeval.GatherReviews("", tx, task, &fp)
		if err != nil {
			return err
		}
		followup, err := doneeval.ReadReviewFollowup(tx, s)
		if err != nil {
			return err
		}
		if followup == nil || followup.RoundID != roundID || followup.Review != nil {
			return fmt.Errorf("review return needs current CHANGES with open majors and no complete fresh answers")
		}
		expected, err := returnReworkEffects(tx, task, h.HoldID, event.OccurredAt)
		if err != nil {
			return err
		}
		if !currentValuesEqual(event.Effects, expected) {
			return fmt.Errorf("review return Effects differ from the atomic return")
		}
		return nil
	}
	return fmt.Errorf("review return must name an earlier round of the task")
}
