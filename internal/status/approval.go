package status

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/decisionview"
	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/next"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

const defaultReturnClaimAction = "fid next --claim in the builder's worktree"

func ApprovalUnavailableWarning(task string, cause error) Warning {
	return NewWarning("approval-unavailable", task+" approval unavailable: "+cause.Error(),
		"restore the hand-off's recorded base and head objects locally, then fid show "+task,
		map[string]any{"task_id": task, "problem": cause.Error()})
}

func (result *Result) readApproval(root string, conn reviewrecord.Queryer, task string, observation next.ReviewObservation) error {
	h, err := reviewrecord.LatestHandoff(conn, task)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var approval decisionview.Approval
	if fp := observation.Snapshot.Fingerprint; observation.Err == nil && fp.Algorithm != "" {
		approval, err = decisionview.ReadApprovalWithFingerprint(conn, h, fp)
	} else {
		approval, err = decisionview.ReadApproval(root, conn, h)
	}
	var failure *fingerprint.Failure
	if errors.As(err, &failure) {
		result.Warnings = append(result.Warnings, ApprovalUnavailableWarning(task, err))
	} else if err != nil {
		return err
	}
	result.approvals[task] = approval
	return nil
}

func (result *Result) addReviewAction(root string, conn reviewrecord.Queryer, task string, observation next.ReviewObservation) error {
	s, err := observation.Snapshot, observation.Err
	var failure *fingerprint.Failure
	if errors.As(err, &failure) {
		if s.Handoff != nil && s.Handoff.Lane != "assured" {
			result.Warnings = append(result.Warnings, NewWarning("review-unavailable", task+" review unavailable: "+err.Error(), "restore the hand-off's recorded base and head objects locally, then fid show "+task, map[string]any{"task_id": task, "problem": err.Error()}))
		} else if s.Handoff != nil {
			// readApproval already warns when existing evidence needs the
			// fingerprint. The first required round needs that warning too.
			for _, warning := range result.Warnings {
				if warning.Kind == "approval-unavailable" && warning.details["task_id"] == task {
					return nil
				}
			}
			result.Warnings = append(result.Warnings, ApprovalUnavailableWarning(task, err))
		}
		return nil
	}
	if err != nil {
		return err
	}
	if s.Handoff == nil {
		return nil
	}
	call, err := reviewrecord.LatestHold(conn, s.Handoff.ID)
	if err != nil {
		return err
	}
	if call != nil && call.Verdict == "HOLD" {
		summary := task + ": held by " + call.Actor + ": " + call.Reason
		result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: "held", Summary: summary, Subject: &Subject{Type: "task", ID: task}})
		return nil
	}
	if result.merges[task] != nil || !doneeval.ReviewsDone(s) {
		return nil
	}
	// A takeover releases this reservation, so next no longer returns the
	// task to its builder. Use the same reservation predicate as next.
	hold, err := holds.CurrentByID(conn, s.Handoff.HoldID)
	if err != nil {
		return err
	}
	if hold.InReview() {
		conflict := observation.Conflict
		if !observation.MergeInspected {
			// Judge selection can stop before inspecting the merge, even when
			// Routine work needs no fingerprint to offer its merge action.
			conflict, _ = defaultconflict.Inspect(root, s.Handoff.ID, s.Handoff.Head)
		}
		if limit := observation.BehindLimit; limit != nil && limit.Reached() {
			summary := fmt.Sprintf("%s reached its cap of %d clean default-behind updates (%d completed)", task, limit.Cap, limit.Count)
			action := fmt.Sprintf("fid rework allow %s --rounds <n> --actor human:<name> --reason <text> or fid takeover %s --actor human:<name> --reason <text> or merge PR %s manually after checking it", task, task, s.Handoff.PR)
			result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: "default-behind-cap", Summary: summary, NextAction: &action, Subject: &Subject{Type: "task", ID: task}})
			return nil
		}
		if conflict != nil {
			summary := task + ": PR no longer merges into " + conflict.DefaultRef + "; its builder's worktree takes it back"
			if conflict.Cause == "default-behind" {
				summary = task + ": PR base is behind " + conflict.DefaultRef + "; its builder's worktree takes it back"
			}
			action := defaultReturnClaimAction
			if s.Task.Lane == "assured" || s.Handoff.Lane == "assured" {
				action = "run the loop in the builder's worktree to make the PR a draft and claim the update"
			}
			result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: conflict.Cause, Summary: summary, NextAction: &action, Subject: &Subject{Type: "task", ID: task}})
			return nil
		}
	}
	kind, summary, action := "merge", task+": merge PR #"+handoffrecord.PRNumber(s.Handoff.PR), s.Handoff.PR
	if s.EffectiveLane() == "assured" && s.Approval.State != "current" {
		kind, summary = "approval", task+": approve, then merge PR #"+handoffrecord.PRNumber(s.Handoff.PR)
		if reviewrecord.NoOtherModelReview(task, s.Rounds) {
			summary += ", no other-model review"
		}
		action = fmt.Sprintf("fid approve %s --actor human:<name> --reason <text>", task)
	}
	result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: kind, Summary: summary, NextAction: &action, Subject: &Subject{Type: "task", ID: task}})
	return nil
}
