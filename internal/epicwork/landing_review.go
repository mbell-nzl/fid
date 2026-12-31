package epicwork

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

// RecordLandingReview records an attributed primary, separate or judge review
// of the epic's exact locally observed branch tip. Its result is safe to show
// to the person even when the input is a sealed judge verdict.
func RecordLandingReview(o Options, b epicreview.Binding, in reviewrecord.Input) (epicreview.View, error) {
	return writeLandingReview(o, epicreview.Record{Binding: b, Kind: in.Stream, Review: &in})
}

// RecordLandingRollback records the rollback plan for the same binding as
// the reviews. It is required regardless of any task waivers or lane policy.
func RecordLandingRollback(o Options, b epicreview.Binding, rollback string) (epicreview.View, error) {
	return writeLandingReview(o, epicreview.Record{Binding: b, Kind: epicreview.Rollback, Rollback: rollback})
}

func writeLandingReview(o Options, record epicreview.Record) (epicreview.View, error) {
	if err := epicrun.RequireEnabled(); err != nil {
		return epicreview.View{}, err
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
		effect, err := journal.EpicLandingReviewEffect(record)
		if err != nil {
			return err
		}
		result, err = epicreview.Visible(q, record, &binding)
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

func landingReviewBinding(root string, run epicrun.Permission) (epicreview.Binding, error) {
	source, err := policy.ComparisonSource(root, run.Target())
	if err != nil {
		return epicreview.Binding{}, err
	}
	return epicreview.Binding{EpicID: run.EpicID, RunID: run.ID, ApprovalID: run.ApprovalID, Head: source.Commit}, nil
}

// ReadLandingReviews presents the latest run's history. Only evidence for
// the current approval and locally known epic tip can count. If those facts
// are unavailable, the history remains readable with no current receipts.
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
	if view == nil {
		return epicreview.Evidence{Records: []epicreview.View{}}, nil
	}
	var current *epicreview.Binding
	if view.State == "current" {
		binding, err := landingReviewBinding(root, epicrun.Approved(view.Run, view.Reapprovals))
		if err == nil {
			current = &binding
		}
	}
	return epicreview.Read(q, view.Run.ID, current)
}
