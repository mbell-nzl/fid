package mergework

import (
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

type epicMergeSnapshot struct {
	Permit  EpicMergePermit
	History epicmerge.BranchHistory
}

func readEpicMerge(o Options, request EpicMergeRequest) (epicMergeSnapshot, error) {
	var snapshot epicMergeSnapshot
	err := withWrite(o, func(ctx writeContext) (journal.Event, error) {
		var err error
		snapshot, err = epicLocalSnapshot(o, ctx.conn, request)
		return journal.Event{}, err
	})
	return snapshot, err
}

// epicLocalSnapshot reads permission from a refreshed projection under the ledger lock.
// The caller accounts for replays onto main outside the ledger lock, then
// verifies this snapshot again before using it. The merge-intent writer also
// compares this snapshot in its append transaction.
func epicLocalSnapshot(o Options, q reviewrecord.Queryer, request EpicMergeRequest) (epicMergeSnapshot, error) {
	var snapshot epicMergeSnapshot
	run, err := epicrun.CurrentForTask(q, o.WorkspaceRoot, o.TaskID)
	if err != nil {
		return snapshot, err
	}
	if run == nil || !run.Target().Equal(&request.Target) {
		return snapshot, fmt.Errorf("task does not belong to the proposed current epic run and target")
	}
	owns, err := run.OwnsTask(q, o.TaskID)
	if err != nil {
		return snapshot, err
	}
	if !owns {
		return snapshot, fmt.Errorf("task does not belong to the proposed current epic run")
	}
	repair, err := epicrun.ReadRepair(q, o.TaskID)
	if err != nil {
		return snapshot, err
	}
	if err := epicmerge.RequireNoAttempt(q, run.ID, o.TaskID); err != nil {
		return snapshot, err
	}
	h, err := reviewrecord.LatestHandoff(q, o.TaskID)
	if err != nil {
		return snapshot, err
	}
	if h.Validate() != nil || h.TaskID != o.TaskID || !h.Target.Equal(&request.Target) || h.ID != request.HandoffID || h.PR != request.PR || h.Head != request.Head || h.Base != request.Base {
		return snapshot, fmt.Errorf("epic merge request differs from the latest hand-off")
	}
	if err := epicmerge.CheckStops(q, h.TaskID, h.ID, h.HoldID); err != nil {
		return snapshot, err
	}
	loaded, err := policy.Load(o.WorkspaceRoot)
	if err != nil {
		return snapshot, err
	}
	if loaded.Source.Commit == "" || loaded.Source.Ref != run.Base.Ref {
		return snapshot, fmt.Errorf("default branch policy unavailable or changed identity")
	}
	if len(loaded.Effective.RequiredGitHubChecks) == 0 {
		return snapshot, fmt.Errorf("GitHub checks are not configured")
	}
	target, err := policy.ComparisonSource(o.WorkspaceRoot, h.Target)
	if err != nil {
		return snapshot, err
	}
	history, err := epicmerge.CaptureBranchHistory(q, o.WorkspaceRoot, *run, loaded.Source, target)
	snapshot.History = history
	if target.Commit != h.Base {
		if err != nil {
			return snapshot, fmt.Errorf("hand-off base differs from current epic branch %s: %w", target.Ref, err)
		}
		return snapshot, fmt.Errorf("hand-off base differs from current epic branch %s at %s", target.Ref, target.Commit)
	}
	if err != nil {
		return snapshot, err
	}
	tree, err := policy.MergeTree(o.WorkspaceRoot, h.Base, h.Head)
	if err != nil {
		return snapshot, err
	}
	if tree != h.Tree {
		return snapshot, fmt.Errorf("hand-off tree differs from proposed merge tree")
	}
	fp, err := reviewrecord.ReviewFingerprint(o.WorkspaceRoot, q, o.TaskID, h.Base, h.Head)
	if err != nil {
		return snapshot, err
	}
	s, err := doneeval.GatherReviews(o.WorkspaceRoot, q, o.TaskID, &fp)
	if err != nil {
		return snapshot, err
	}
	if s.Task.Kind != "task" || s.Task.State != "in_review" || s.Task.Lane != h.Lane || s.Policy == nil {
		return snapshot, fmt.Errorf("epic merge requires an in-review task with current lane and hand-off policy")
	}
	var repairPaths []string
	var blockedPaths []string
	if repair == nil {
		blockedPaths, err = verifyEpicPaths(o.WorkspaceRoot, h, run.ProtectedPaths, target, *s.Policy, loaded.Effective)
	} else {
		blockedPaths, repairPaths, err = verifyRepairUpdate(o.WorkspaceRoot, *run, *repair, h, target, loaded.Source, *s.Policy, loaded.Effective)
	}
	if err != nil {
		return snapshot, err
	}
	reviews, err := epicmerge.ApprovingReviews(q, s, loaded.Effective)
	if err != nil {
		return snapshot, err
	}
	checks, err := epicmerge.CountingChecks(o.WorkspaceRoot, q, h, s.EffectiveLane(), *s.Policy, loaded.Effective, true)
	if err != nil {
		return snapshot, err
	}
	waiverID := ""
	if s.Waiver.State == "current" && s.Waiver.Decision != nil {
		waiverID = s.Waiver.Decision.ID
	}
	permit := EpicMergePermit{Request: request, TaskID: o.TaskID, Actor: o.Actor, ApprovalID: run.ApprovalID, Repository: run.Repository, Tree: tree,
		Default: loaded.Source, TargetBlockedPaths: blockedPaths, PolicyDigest: loaded.Effective.Digest(), Policy: loaded.Effective, Binding: reviewrecord.Bind(fp), Lane: h.Lane, CheckLane: s.EffectiveLane(), WaiverID: waiverID, ReviewIDs: reviews, CheckIDs: checks, RequiredGitHubChecks: slices.Clone(loaded.Effective.RequiredGitHubChecks)}
	if repair != nil {
		permit.Update, permit.RepairPaths = &repair.Update, repairPaths
	}
	if err := epicmerge.ValidateRepairPermit(permit, repair); err != nil {
		return snapshot, err
	}
	return epicMergeSnapshot{Permit: permit, History: history}, nil
}
