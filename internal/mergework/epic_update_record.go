package mergework

import (
	"context"
	"fmt"
	"reflect"
	"slices"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
)

// RecordCleanEpicUpdateForWork records the confirmed stops observed during
// permission for the clean update, just as for the task merge command.
func RecordCleanEpicUpdateForWork(ctx context.Context, o Options, request EpicMergeRequest, early string, runner github.Runner) (epicmerge.Attempt, error) {
	o.recordRunStops = true
	return RecordCleanEpicUpdate(ctx, o, request, early, runner)
}

// RecordCleanEpicUpdate independently computes the clean result. Neither a
// loop's preview nor the branch it publishes suffices to skip review.
func RecordCleanEpicUpdate(ctx context.Context, o Options, request EpicMergeRequest, early string, runner github.Runner) (epicmerge.Attempt, error) {
	var result epicmerge.Attempt
	if err := updateActor(o); err != nil {
		return result, err
	}
	s, err := readUpdateSnapshot(o, o.TaskID, request.Target.RunID)
	if err != nil {
		return result, recordLocalEpicStop(ctx, o, s.History, err, "merge.epic-record", runner)
	}
	plan, err := inspectUpdate(o, s, early)
	if err != nil {
		return result, err
	}
	if plan.Update == nil || request.HandoffID != "" || request.Base != s.History.Epic.Commit || !s.Run.Target().Equal(&request.Target) {
		return result, fmt.Errorf("clean update request differs from the current idle run")
	}
	u := plan.Update
	expected := epicmerge.UpdateTree{Tree: u.Tree, Conflicts: u.Conflicts}
	if err := epicmerge.VerifyCleanUpdate(o.WorkspaceRoot, request.Base, u.Main.Commit, request.Head, expected); err != nil {
		return result, err
	}
	p := EpicMergePermit{Request: request, Update: u, Actor: o.Actor, ApprovalID: s.Run.ApprovalID, Repository: s.Run.Repository,
		Tree: u.Tree, Default: s.History.Default, Policy: s.Policy, PolicyDigest: s.Policy.Digest(), RequiredGitHubChecks: slices.Clone(s.Policy.RequiredGitHubChecks)}
	if err := s.History.AccountMain(o.WorkspaceRoot); err != nil {
		return result, recordLocalEpicStop(ctx, o, s.History, err, "merge.epic-record", runner)
	}
	remote, err := observeEpicMerge(ctx, o.WorkspaceRoot, epicMergeSnapshot{Permit: p, History: s.History}, runner)
	if err != nil {
		return result, recordEpicStop(o, s.History, err, "merge.epic-record")
	}
	var failedHistory epicmerge.BranchHistory
	err = withWrite(o, func(w writeContext) (journal.Event, error) {
		fresh, err := captureUpdate(o, w, o.TaskID, request.Target.RunID)
		if err != nil {
			failedHistory = fresh.History
			return journal.Event{}, err
		}
		if !reflect.DeepEqual(s, fresh) {
			return journal.Event{}, fmt.Errorf("epic update permission changed before attempt")
		}
		if err := ctx.Err(); err != nil {
			return journal.Event{}, err
		}
		id, err := w.id("EMA", "epic_task_merge_attempts")
		if err != nil {
			return journal.Event{}, err
		}
		result = epicmerge.Attempt{ID: id, Attribution: epicmerge.Attribution, Method: "merge", At: w.at, Permit: remote}
		effect, err := journal.EpicMergeAttemptEffect(result)
		if err != nil {
			return journal.Event{}, err
		}
		return journal.Event{EventType: journal.EpicMergeAttemptFamily, CommandName: journal.EpicMergeAttemptFamily, Aggregate: journal.Aggregate{ID: id, Type: "epic-merge-attempt"}, Effects: []journal.Effect{effect}}, nil
	})
	if err != nil {
		return epicmerge.Attempt{}, recordLocalEpicStop(ctx, o, failedHistory, err, "merge.epic-record", runner)
	}
	return result, nil
}
