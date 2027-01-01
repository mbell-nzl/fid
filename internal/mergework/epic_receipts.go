package mergework

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
)

// RecordEpicTaskMerge is the loop-facing operation, recording definite stop
// observations from either permission read before recording any merge intent.
func RecordEpicTaskMerge(ctx context.Context, o Options, request EpicMergeRequest, runner github.Runner) (epicmerge.Attempt, error) {
	o.recordRunStops = true
	permit, err := PrepareEpicMerge(ctx, o, request, runner)
	if err != nil {
		return epicmerge.Attempt{}, err
	}
	return RecordEpicMergeAttempt(ctx, o, permit, runner)
}

// RecordEpicMergeAttempt rechecks remote permission, then rechecks the local
// gates under the same lock as the durable intent. Only a successful new
// receipt authorizes sending the exact-head merge once. After interruption,
// read the attempt and ObserveEpicMerge; never resend from a retry receipt.
func RecordEpicMergeAttempt(ctx context.Context, o Options, permit EpicMergePermit, runner github.Runner) (epicmerge.Attempt, error) {
	var result epicmerge.Attempt
	fresh, err := recheckEpicMerge(ctx, o, permit, runner)
	if err != nil {
		return result, err
	}
	var failedHistory epicmerge.BranchHistory
	err = withWrite(o, func(w writeContext) (journal.Event, error) {
		local, err := epicLocalSnapshot(o, w.conn, fresh.Permit.Request)
		if err != nil {
			failedHistory = local.History
			return journal.Event{}, err
		}
		local.Permit.CI, local.Permit.RollbackDigest, local.Permit.DefaultCI = fresh.Permit.CI, fresh.Permit.RollbackDigest, fresh.Permit.DefaultCI
		local.Permit.RepairResolution = fresh.Permit.RepairResolution
		local.Permit.UpdateCI = fresh.Permit.UpdateCI
		if !reflect.DeepEqual(local, fresh) {
			return journal.Event{}, fmt.Errorf("epic merge permission changed before attempt")
		}
		if err := ctx.Err(); err != nil {
			return journal.Event{}, err
		}
		id, err := w.id("EMA", "epic_task_merge_attempts")
		if err != nil {
			return journal.Event{}, err
		}
		result = epicmerge.Attempt{ID: id, Attribution: epicmerge.Attribution, Method: "merge", At: w.at, Permit: fresh.Permit}
		effect, err := journal.EpicMergeAttemptEffect(result)
		if err != nil {
			return journal.Event{}, err
		}
		return journal.Event{EventType: journal.EpicMergeAttemptFamily, CommandName: journal.EpicMergeAttemptFamily, Aggregate: journal.Aggregate{ID: id, Type: "epic-merge-attempt"}, Effects: []journal.Effect{effect}}, nil
	})
	if err != nil {
		return epicmerge.Attempt{}, fmt.Errorf("record epic merge attempt: %w", recordLocalEpicStop(ctx, o, failedHistory, err, "merge.epic-record", runner))
	}
	return result, nil
}

// ObserveEpicMerge reconciles a previously recorded attempt using GitHub,
// even if permission was withdrawn after the attempt. It never sends a
// merge request. An open PR or unavailable observation leaves an intent
// pending. A confirmed mismatch or closed unmerged PR is durable and refused.
func ObserveEpicMerge(ctx context.Context, o Options, attemptID string, runner github.Runner) (epicmerge.Observation, error) {
	if err := epicrun.RequireEnabled(); err != nil {
		return epicmerge.Observation{}, err
	}
	if !strings.HasPrefix(o.Actor, "agent:") || !policy.Allows(o.Actor, policy.WorkSet) {
		return epicmerge.Observation{}, fmt.Errorf("epic merge observation requires an agent work actor")
	}
	var a epicmerge.Attempt
	var observed epicmerge.Observation
	err := withWrite(o, func(w writeContext) (journal.Event, error) {
		var err error
		a, err = epicmerge.ReadAttempt(w.conn, attemptID)
		if err != nil {
			return journal.Event{}, err
		}
		subject := a.Permit.TaskID
		if a.Permit.CleanUpdate() {
			subject = a.Permit.Update.EpicID
		}
		if subject != o.TaskID {
			return journal.Event{}, fmt.Errorf("epic merge attempt belongs to another task")
		}
		observed, err = epicmerge.ReadObservation(w.conn, attemptID)
		if err == sql.ErrNoRows {
			err = nil
		}
		return journal.Event{}, err
	})
	if err != nil {
		return epicmerge.Observation{}, err
	}
	if observed.ID != "" {
		return observed, observationRefusal(observed)
	}
	observed, err = readEpicObservation(ctx, o, a, runner)
	if err != nil {
		return epicmerge.Observation{}, err
	}
	err = withWrite(o, func(w writeContext) (journal.Event, error) {
		prior, err := epicmerge.ReadObservation(w.conn, a.ID)
		if err == nil {
			observed = prior
			return journal.Event{}, nil
		}
		if err != sql.ErrNoRows {
			return journal.Event{}, err
		}
		observed.ID, err = w.id("EMO", "epic_task_merge_observations")
		if err != nil {
			return journal.Event{}, err
		}
		observed.At = w.at
		effects, err := journal.EpicMergeObservationEffects(w.conn, a, &observed)
		if err != nil {
			return journal.Event{}, err
		}
		return journal.Event{EventType: journal.EpicMergeObservationFamily, CommandName: journal.EpicMergeObservationFamily, Aggregate: journal.Aggregate{ID: observed.ID, Type: "epic-merge-observation"}, Effects: effects}, nil
	})
	if err != nil {
		return epicmerge.Observation{}, err
	}
	return observed, observationRefusal(observed)
}

func observationRefusal(o epicmerge.Observation) error {
	if o.State == "CLOSED" {
		return fmt.Errorf("epic merge attempt %s: GitHub reports PR closed without merging", o.AttemptID)
	}
	if !o.InEpic {
		return fmt.Errorf("epic merge %s could not be verified against the attempt's time, PR, parents, tree, branch tip and task reservation; reconcile the run", o.Commit.SHA)
	}
	return nil
}

func readEpicObservation(ctx context.Context, o Options, a epicmerge.Attempt, runner github.Runner) (epicmerge.Observation, error) {
	p := a.Permit
	repo, err := github.ParseOrigin("https://github.com/" + p.Repository)
	if err != nil {
		return epicmerge.Observation{}, err
	}
	client, err := github.New(repo, p.Request.Target.Branch, runner)
	if err != nil {
		return epicmerge.Observation{}, err
	}
	pr, err := client.PRAtAnyBase(ctx, p.Request.PR)
	if err != nil {
		return epicmerge.Observation{}, err
	}
	observed := epicmerge.Observation{AttemptID: a.ID, Actor: o.Actor, PR: pr.URL, Repository: pr.BaseRepository.String(), State: pr.State, Branch: pr.BaseRef, Head: pr.HeadSHA, CrossRepository: pr.CrossRepository}
	if pr.State == "CLOSED" {
		return observed, nil
	}
	if !pr.Merged || pr.MergedAt == nil {
		return epicmerge.Observation{}, fmt.Errorf("epic merge attempt %s not confirmed by GitHub; do not resend", a.ID)
	}
	commit, err := client.Commit(ctx, pr.MergeCommit)
	if err != nil {
		return epicmerge.Observation{}, err
	}
	tip, err := client.DefaultTip(ctx)
	if err != nil {
		return epicmerge.Observation{}, err
	}
	observed.Commit, observed.TargetTip, observed.MergedAt = commit, tip, pr.MergedAt.UTC().Format(time.RFC3339)
	return observed, nil
}
