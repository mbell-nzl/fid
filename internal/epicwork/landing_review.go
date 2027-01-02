package epicwork

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/policysnapshot"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

// RecordLandingReview refuses the obsolete head-only rehearsal input.
// Current callers submit the full landing binding with SubmitLandingReview.
func RecordLandingReview(o Options, b epicreview.Binding, in reviewrecord.Input) (epicreview.View, error) {
	return writeLandingReview(o, epicreview.Record{Binding: b, Kind: in.Stream, Review: &in})
}

// RecordLandingRollback refuses the obsolete head-only rehearsal input.
func RecordLandingRollback(o Options, b epicreview.Binding, rollback string) (epicreview.View, error) {
	return writeLandingReview(o, epicreview.Record{Binding: b, Kind: epicreview.Rollback, Rollback: rollback})
}

// SubmitLandingReview is the loop's exact-head page writer. The plan and
// evidence are re-read under the same lock used to append the review.
func SubmitLandingReview(o Options, runID string, in epicreview.Submission) (epicreview.View, error) {
	if !in.Binding.Valid() || in.Binding.RunID != runID {
		return epicreview.View{}, fmt.Errorf("epic review requires the exact landing binding")
	}
	r := epicreview.Record{Binding: epicreview.ReviewBinding(in.Binding), Landing: &in.Binding, Review: in.Review, Assessment: in.Assessment, Rollback: in.Rollback, Kind: epicreview.Rollback}
	if in.Review != nil {
		r.Kind = in.Review.Stream
	}
	return writeLandingReview(o, r)
}

func requireLandingReview(q reviewrecord.Queryer, root string, r epicreview.Record) error {
	plan, err := epiclanding.Plan(q, root, r.Binding.EpicID, r.Binding.RunID)
	if err != nil {
		return err
	}
	if plan.Binding == nil || *plan.Binding != *r.Landing {
		return fmt.Errorf("epic landing review binding changed")
	}
	if len(plan.MissingChecks) != 0 || !plan.CICurrent {
		return fmt.Errorf("whole-epic reviews require current checks and CI")
	}
	for _, v := range plan.MissingValidations {
		if strings.HasPrefix(v.Verifier, "check:") {
			return fmt.Errorf("whole-epic reviews require current check validation %s", v.ID)
		}
	}
	if r.Assessment != nil {
		return r.Assessment.CheckCommits(plan.WholeReview.Commits)
	}
	return nil
}

func writeLandingReview(o Options, record epicreview.Record) (epicreview.View, error) {
	if err := epicrun.RequireEnabled(); err != nil {
		return epicreview.View{}, err
	}
	if record.Landing == nil {
		return epicreview.View{}, fmt.Errorf("head-only epic landing reviews are from an earlier rehearsal build; use the exact landing binding")
	}
	if !policy.Allows(o.Actor, policy.WorkSet) || record.Binding.EpicID != o.EpicID {
		return epicreview.View{}, fmt.Errorf("epic landing review requires a work actor and matching epic")
	}
	var result epicreview.View
	err := journal.WithLock(o.WorkspaceRoot, journal.LockOwner{Command: "fid record epic landing review"}, func(lock *journal.WriteLock) error {
		if _, err := journal.EnsureProjectionFreshWithLock(lock, o.MigrationsFS); err != nil {
			return err
		}
		q, err := reviewwork.OpenProjection(o.WorkspaceRoot)
		if err != nil {
			return err
		}
		defer func() { _ = q.Close() }()
		run, err := epicrun.RequireCurrent(q, o.WorkspaceRoot, o.EpicID, record.Binding.RunID)
		if err != nil {
			return err
		}
		binding, err := landingReviewBinding(o.WorkspaceRoot, run)
		if err != nil {
			return err
		}
		if record.Binding != binding {
			return fmt.Errorf("epic landing review requires the current approval and branch head")
		}
		if err := requireLandingReview(q, o.WorkspaceRoot, record); err != nil {
			return err
		}
		record.ID, err = journal.GenerateID("ELR", func(id string) (bool, error) {
			var exists bool
			err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM epic_landing_reviews WHERE id=?)`, id).Scan(&exists)
			return exists, err
		})
		if err != nil {
			return err
		}
		at := o.now()
		record.RecordedBy, record.At = o.Actor, at.Format(time.RFC3339)
		if err := epicreview.Admit(q, record); err != nil {
			return err
		}
		if err := bindReviewEvidence(lock, q, o.WorkspaceRoot, &record, at); err != nil {
			return err
		}
		effect, err := journal.EpicLandingReviewEffect(record)
		if err != nil {
			return err
		}
		result, err = epicreview.Visible(q, record, record.Landing)
		if err != nil {
			return err
		}
		actorType, actorID, _ := strings.Cut(o.Actor, ":")
		event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: journal.EpicLandingReviewFamily, CommandName: journal.EpicLandingReviewFamily,
			Aggregate:  journal.Aggregate{Type: "epic-landing-review", ID: record.ID, Sequence: 1},
			OccurredAt: at, ActorV2: journal.EventActor{ActorType: actorType, ActorID: actorID, Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"},
			Effects: []journal.Effect{effect}}
		_, err = journal.CommitEvent(lock, q, event)
		return err
	})
	if err != nil {
		return epicreview.View{}, fmt.Errorf("record epic landing review: %w", err)
	}
	return result, nil
}

func bindReviewEvidence(lock *journal.WriteLock, q *sql.DB, root string, r *epicreview.Record, at time.Time) error {
	loaded, err := policy.Load(root)
	if err != nil {
		return err
	}
	if loaded.Source.Commit != r.Landing.Base {
		return fmt.Errorf("default branch changed while recording whole-epic review")
	}
	if err := policysnapshot.Ensure(lock, q, loaded, at); err != nil {
		return err
	}
	evidence, _, err := epiclanding.ReviewEvidence(q, *r.Landing)
	if err != nil {
		return err
	}
	r.Evidence = &evidence
	return nil
}

func landingReviewBinding(root string, run epicrun.Permission) (epicreview.Binding, error) {
	source, err := policy.ComparisonSource(root, run.Target())
	if err != nil {
		return epicreview.Binding{}, err
	}
	return epicreview.Binding{EpicID: run.EpicID, RunID: run.ID, ApprovalID: run.ApprovalID, Head: source.Commit}, nil
}

// ReadLandingReviews presents the latest run's history. Only evidence for
// the current approval, both locally known tips and tested tree can count.
// If those facts are unavailable, the history remains readable with no current receipts.
func ReadLandingReviews(o Options) (epicreview.Evidence, error) {
	q, cleanup, err := journal.OpenReadOnlyProjection(o.WorkspaceRoot, o.MigrationsFS)
	if err != nil {
		return epicreview.Evidence{}, err
	}
	defer cleanup()
	tx, err := q.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return epicreview.Evidence{}, err
	}
	defer func() { _ = tx.Rollback() }()
	view, err := epicrun.Current(tx, o.WorkspaceRoot, o.EpicID)
	if err != nil {
		return epicreview.Evidence{}, err
	}
	return readLandingReviews(tx, o.WorkspaceRoot, view)
}

func readLandingReviews(q reviewrecord.Queryer, root string, view *epicrun.View) (epicreview.Evidence, error) {
	var landing *epicrecord.LandingBinding
	if view != nil && view.State == "current" {
		if b, err := epiclanding.Binding(q, root, epicrun.Approved(view.Run, view.Reapprovals)); err == nil {
			landing = &b
		}
	}
	return readLandingReviewsAt(q, view, landing)
}

// The report supplies the same landing binding it used for its check and CI
// facts. Only full landing bindings can count.
func readLandingReviewsAt(q reviewrecord.Queryer, view *epicrun.View, landing *epicrecord.LandingBinding) (epicreview.Evidence, error) {
	if view == nil {
		return epicreview.Evidence{Records: []epicreview.View{}}, nil
	}
	return epicreview.Read(q, view.Run.ID, landing)
}
