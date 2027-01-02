package mergework

import (
	"context"
	"fmt"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
)

type LandingFixRequest struct {
	PR, ReviewID string
	FailedCI     bool
}

// RecordLandingFix reserves one Assured repair at the finished task boundary.
// The ordinary repair writer rechecks the captured run and tips under lock.
func RecordLandingFix(ctx context.Context, o Options, b epicrecord.LandingBinding, request LandingFixRequest, runner github.Runner) (UpdatePlan, error) {
	const command = "merge.epic-landing"
	o.recordRunStops = true
	if err := updateActor(o); err != nil {
		return UpdatePlan{}, err
	}
	if request.ReviewID == "" && !request.FailedCI {
		return UpdatePlan{}, fmt.Errorf("whole-epic fix requires a review finding or failed draft CI")
	}
	fix := epicrun.LandingFix{PR: request.PR, ReviewID: request.ReviewID}
	s, err := readUpdateSnapshot(o, b.EpicID, b.RunID)
	if err != nil {
		return UpdatePlan{}, recordLocalEpicStop(ctx, o, s.History, err, command, runner)
	}
	h := s.History
	if !s.Finished || h.ApprovalID != b.ApprovalID || h.Epic.Commit != b.Head || h.Default.Commit != b.Base {
		return UpdatePlan{}, fmt.Errorf("whole-epic fix requires the current finished landing binding")
	}
	needed, err := epicmerge.UpdateNeeded(o.WorkspaceRoot, b.Head, b.Base)
	if err != nil {
		return UpdatePlan{}, err
	}
	if needed {
		return UpdatePlan{}, fmt.Errorf("whole-epic fix requires main already in the epic")
	}
	tree, err := epicmerge.InspectUpdateTree(o.WorkspaceRoot, b.Head, b.Base)
	if err != nil {
		return UpdatePlan{}, err
	}
	if tree.Tree != b.Tree || len(tree.Conflicts) != 0 {
		return UpdatePlan{}, fmt.Errorf("whole-epic fix differs from the landing tree")
	}
	ci, err := verifyUpdateSource(ctx, o, s, command, runner)
	if err != nil {
		return UpdatePlan{}, err
	}
	repo, err := github.ParseOrigin("https://github.com/" + h.Repository)
	if err != nil {
		return UpdatePlan{}, err
	}
	client, err := github.New(repo, strings.TrimPrefix(h.Default.Ref, "origin/"), runner)
	if err != nil {
		return UpdatePlan{}, err
	}
	pr, err := client.EpicLandingPR(ctx, fix.PR)
	if err != nil {
		return UpdatePlan{}, err
	}
	if pr.HeadRef != s.Run.Branch || pr.HeadSHA != b.Head || pr.BaseSHA != b.Base {
		return UpdatePlan{}, fmt.Errorf("whole-epic fix requires the exact landing draft")
	}
	if request.FailedCI {
		failure, err := client.ConfirmEpicPRFailure(ctx, pr)
		if err != nil {
			return UpdatePlan{}, err
		}
		if failure == nil {
			return UpdatePlan{}, fmt.Errorf("no confirmed required CI job failure on the exact landing draft")
		}
		fix.Failure = failure
	}
	// Reconfirm both tips after the failure or review source was observed.
	target, err := github.New(repo, s.Run.Branch, runner)
	if err != nil {
		return UpdatePlan{}, err
	}
	if err := confirmBranchTips(ctx, client, target, h); err != nil {
		return UpdatePlan{}, err
	}
	fresh, err := client.EpicLandingPR(ctx, fix.PR)
	if err != nil {
		return UpdatePlan{}, err
	}
	if fresh.HeadRef != pr.HeadRef || fresh.HeadSHA != pr.HeadSHA || fresh.BaseSHA != pr.BaseSHA {
		return UpdatePlan{}, fmt.Errorf("landing draft changed before fix creation")
	}
	u := epicrun.Update{EpicID: b.EpicID, Base: b.Head, Main: h.Default, Tree: b.Tree, Conflicts: []string{}, Reason: fix.Reason(repo), LandingFix: &fix}
	return recordUpdateRepair(ctx, o, s, u, ci, runner)
}
