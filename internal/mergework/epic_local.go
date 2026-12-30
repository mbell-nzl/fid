package mergework

import (
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func readEpicMerge(o Options, request EpicMergeRequest) (EpicMergePermit, error) {
	var permit EpicMergePermit
	err := withWrite(o, func(ctx writeContext) (journal.Event, error) {
		var err error
		permit, err = epicLocal(o, ctx.conn, request)
		return journal.Event{}, err
	})
	return permit, err
}

// epicLocal reads permission from a refreshed projection under the ledger lock.
// The later merge-intent writer can use the same gate in its append transaction.
func epicLocal(o Options, q reviewrecord.Queryer, request EpicMergeRequest) (EpicMergePermit, error) {
	var p EpicMergePermit
	run, err := epicrun.CurrentForTask(q, o.WorkspaceRoot, o.TaskID)
	if err != nil {
		return p, err
	}
	if run == nil || !run.ContainsTask(o.TaskID) || !run.Target().Equal(&request.Target) {
		return p, fmt.Errorf("task does not belong to the proposed current epic run and target")
	}
	if err := epicmerge.RequireNoAttempt(q, run.ID, o.TaskID); err != nil {
		return p, err
	}
	h, err := reviewrecord.LatestHandoff(q, o.TaskID)
	if err != nil {
		return p, err
	}
	if h.Validate() != nil || h.TaskID != o.TaskID || !h.Target.Equal(&request.Target) || h.ID != request.HandoffID || h.PR != request.PR || h.Head != request.Head || h.Base != request.Base {
		return p, fmt.Errorf("epic merge request differs from the latest hand-off")
	}
	if err := epicmerge.CheckStops(q, h.TaskID, h.ID, h.HoldID); err != nil {
		return p, err
	}
	loaded, err := policy.Load(o.WorkspaceRoot)
	if err != nil {
		return p, err
	}
	if loaded.Source.Commit == "" || loaded.Source.Ref != run.Base.Ref {
		return p, fmt.Errorf("default branch policy unavailable or changed identity")
	}
	if len(loaded.Effective.RequiredGitHubChecks) == 0 {
		return p, fmt.Errorf("GitHub checks are not configured")
	}
	target, err := policy.ComparisonSource(o.WorkspaceRoot, h.Target)
	if err != nil {
		return p, err
	}
	if target.Commit != h.Base {
		return p, fmt.Errorf("hand-off base differs from current epic branch: %s", target.Ref)
	}
	tree, err := policy.MergeTree(o.WorkspaceRoot, h.Base, h.Head)
	if err != nil {
		return p, err
	}
	if tree != h.Tree {
		return p, fmt.Errorf("hand-off tree differs from proposed merge tree")
	}
	fp, err := fingerprint.Compute(o.WorkspaceRoot, h.Base, h.Head)
	if err != nil {
		return p, err
	}
	s, err := doneeval.GatherReviews(o.WorkspaceRoot, q, o.TaskID, &fp)
	if err != nil {
		return p, err
	}
	if s.Task.Kind != "task" || s.Task.State != "in_review" || s.Task.Lane != h.Lane || s.Policy == nil {
		return p, fmt.Errorf("epic merge requires an in-review task with current lane and hand-off policy")
	}
	blockedPaths, err := verifyEpicPaths(o.WorkspaceRoot, h, run.ProtectedPaths, target, *s.Policy, loaded.Effective)
	if err != nil {
		return p, err
	}
	reviews, err := epicmerge.ApprovingReviews(q, s, loaded.Effective)
	if err != nil {
		return p, err
	}
	checks, err := epicmerge.CountingChecks(o.WorkspaceRoot, q, h, s.EffectiveLane(), *s.Policy, loaded.Effective, true)
	if err != nil {
		return p, err
	}
	waiverID := ""
	if s.Waiver.State == "current" && s.Waiver.Decision != nil {
		waiverID = s.Waiver.Decision.ID
	}
	return EpicMergePermit{Request: request, TaskID: o.TaskID, Actor: o.Actor, ApprovalID: run.ApprovalID, Repository: run.Repository, Tree: tree,
		Default: loaded.Source, TargetBlockedPaths: blockedPaths, PolicyDigest: loaded.Effective.Digest(), Policy: loaded.Effective, Binding: reviewrecord.Bind(fp), Lane: h.Lane, CheckLane: s.EffectiveLane(), WaiverID: waiverID, ReviewIDs: reviews, CheckIDs: checks, RequiredGitHubChecks: slices.Clone(loaded.Effective.RequiredGitHubChecks)}, nil
}
