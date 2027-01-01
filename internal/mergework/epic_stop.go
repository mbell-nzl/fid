package mergework

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
)

// A local tracking ref may simply be behind GitHub. Verify its exact tip
// before making an unaccounted-history diagnosis durable.
func recordLocalEpicStop(ctx context.Context, o Options, history epicmerge.BranchHistory, cause error, command string, runner github.Runner) error {
	var broken *epicmerge.HistoryError
	if !o.recordRunStops || !errors.As(cause, &broken) {
		return cause
	}
	repository, err := github.ParseOrigin("https://github.com/" + history.Repository)
	if err != nil {
		return err
	}
	main, err := github.New(repository, strings.TrimPrefix(history.Default.Ref, "origin/"), runner)
	if err != nil {
		return err
	}
	target, err := github.New(repository, strings.TrimPrefix(history.Epic.Ref, "origin/"), runner)
	if err != nil {
		return err
	}
	if err := confirmBranchTips(ctx, main, target, history); err != nil {
		return fmt.Errorf("%w (branch verification: %v)", cause, err)
	}
	return recordEpicStop(o, history, cause, command)
}

// Preserve definite external failures even when the branches or CI change
// later. A failed request, pending CI or missing local evidence can be retried
// without inventing a failed observation.
func recordEpicStop(o Options, history epicmerge.BranchHistory, cause error, command string) error {
	if !o.recordRunStops {
		return cause
	}
	var ci *github.DefaultCIRed
	var broken *epicmerge.HistoryError
	stop := epicrun.ObservedStop{RunID: history.RunID, ApprovalID: history.ApprovalID, Repository: history.Repository,
		Default: history.Default, Epic: history.Epic, Reason: cause.Error(), Actor: o.Actor}
	switch {
	case errors.As(cause, &ci):
		// Permission also checks a repair's historical pinned source. A
		// failure there cannot attest red CI on the observed default tip.
		if ci.CI.Commit != history.Default.Commit {
			return cause
		}
		stop.Kind, stop.CI = epicrun.MainCIRed, ci.CI.Runs
		stop.Reason = ci.Error()
	case errors.As(cause, &broken):
		stop.Kind = epicrun.HistoryViolation
	default:
		return cause
	}
	return appendEpicStop(o, history, stop, cause, command, broken != nil && !broken.WrongTargetPR)
}

func appendEpicStop(o Options, history epicmerge.BranchHistory, stop epicrun.ObservedStop, cause error, command string, requireCurrentHistory bool) error {
	if !o.recordRunStops {
		return cause
	}
	err := withWrite(o, func(w writeContext) (journal.Event, error) {
		open, err := epicrun.Open(w.conn)
		if err != nil {
			return journal.Event{}, err
		}
		if open == nil || open.ID != stop.RunID {
			return journal.Event{}, fmt.Errorf("epic run changed before recording the stop")
		}
		// Retain one active stop of each kind. Clearing CI must never
		// discard a concurrently confirmed history violation.
		active, err := epicrun.ActiveObservedStopOfKind(w.conn, open.ID, stop.Kind)
		if err != nil || active != nil {
			return journal.Event{}, err
		}
		approvals, err := epicrun.ReadReapprovals(w.conn, open.ID)
		if err != nil {
			return journal.Event{}, err
		}
		// Graph accounting and restricted update inspection depend on
		// the current approval and fetched branch tips. Confirmed CI and
		// wrong-target PR facts survive a fetch or re-approval.
		if requireCurrentHistory {
			run := epicrun.Approved(*open, approvals)
			if run.ApprovalID != stop.ApprovalID {
				return journal.Event{}, fmt.Errorf("epic run approval changed before recording the stop")
			}
			main, err := policy.DefaultSource(o.WorkspaceRoot)
			if err != nil {
				return journal.Event{}, err
			}
			target, err := policy.ComparisonSource(o.WorkspaceRoot, run.Target())
			if err != nil {
				return journal.Event{}, err
			}
			if main != stop.Default || target != stop.Epic {
				return journal.Event{}, fmt.Errorf("epic branch tips changed before recording the stop")
			}
			// Every captured merge has one immutable, counted receipt.
			// A new attempt may account for a merge observed during the
			// remote read, even before the tracking branch is fetched.
			receipts, err := epicmerge.RunReceipts(w.conn, open.ID)
			if err != nil {
				return journal.Event{}, err
			}
			if len(receipts) != len(history.Merges) {
				return journal.Event{}, fmt.Errorf("epic merge receipts changed before recording the stop")
			}
		}
		stop.ID, err = w.id("ERS", "epic_run_stops")
		if err != nil {
			return journal.Event{}, err
		}
		stop.At = w.at
		if err := stop.Validate(*open, approvals); err != nil {
			return journal.Event{}, err
		}
		raw, err := journal.MarshalCanonicalJSON(stop)
		if err != nil {
			return journal.Event{}, err
		}
		return journal.Event{EventType: "epic.run-stopped", CommandName: command, Aggregate: journal.Aggregate{ID: stop.ID, Type: "epic-run-stop"}, Effects: []journal.Effect{{Op: "insert", Table: "epic_run_stops", PK: map[string]any{"id": stop.ID}, Values: map[string]any{"epic_run_id": stop.RunID, "record_json": string(raw)}}}}, nil
	})
	if err != nil {
		return fmt.Errorf("%w (record epic run stop: %v)", cause, err)
	}
	return cause
}

func clearEpicCIStop(ctx writeContext, o Options, reason string) (journal.Event, map[string]any, error) {
	open, err := epicrun.Open(ctx.conn)
	if err != nil {
		return journal.Event{}, nil, err
	}
	if open == nil {
		return journal.Event{}, nil, fmt.Errorf("automatic merges are not stopped")
	}
	stop, err := epicrun.ActiveObservedStopOfKind(ctx.conn, open.ID, epicrun.MainCIRed)
	if err != nil {
		return journal.Event{}, nil, err
	}
	if stop == nil || stop.Kind != epicrun.MainCIRed {
		return journal.Event{}, nil, fmt.Errorf("automatic merges are not stopped by default branch CI")
	}
	id, err := ctx.id("AMC", "epic_run_stop_clears")
	if err != nil {
		return journal.Event{}, nil, err
	}
	result := map[string]any{"id": id, "stop_id": stop.ID, "actor": o.Actor, "reason": reason, "at": ctx.at}
	effect := journal.Effect{Op: "insert", Table: "epic_run_stop_clears", PK: map[string]any{"id": id}, Values: map[string]any{"stop_id": stop.ID, "actor": o.Actor, "reason": reason, "at": ctx.at}}
	return journal.Event{EventType: "epic.run-stop-cleared", CommandName: "merge.clear", Aggregate: journal.Aggregate{ID: id, Type: "epic-run-stop-clear"}, Effects: []journal.Effect{effect}}, result, nil
}
