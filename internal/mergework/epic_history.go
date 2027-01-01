package mergework

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
)

// VerifyEpicRunBranches is the run-level integrity gate, including when no
// task merge is proposed. Call after fetching both branches and reconciling
// outstanding merge attempts, before selecting further work or landing. It
// never fetches, changes refs, or records a merge. A refusal stops the caller.
func VerifyEpicRunBranches(ctx context.Context, o Options, epicID, runID string, runner github.Runner) error {
	_, err := VerifiedEpicRunBranches(ctx, o, epicID, runID, runner)
	return err
}

// VerifiedEpicRunBranches supplies the exact tips that passed branch accounting.
func VerifiedEpicRunBranches(ctx context.Context, o Options, epicID, runID string, runner github.Runner) (epicmerge.BranchHistory, error) {
	if err := epicrun.RequireEnabled(); err != nil {
		return epicmerge.BranchHistory{}, err
	}
	local, err := readRunBranchHistory(o, epicID, runID)
	if err != nil {
		return epicmerge.BranchHistory{}, err
	}
	if err := local.AccountMain(o.WorkspaceRoot); err != nil {
		return epicmerge.BranchHistory{}, err
	}
	repo, err := github.ParseOrigin("https://github.com/" + local.Repository)
	if err != nil {
		return epicmerge.BranchHistory{}, err
	}
	main, err := github.New(repo, strings.TrimPrefix(local.Default.Ref, "origin/"), runner)
	if err != nil {
		return epicmerge.BranchHistory{}, err
	}
	target, err := github.New(repo, strings.TrimPrefix(local.Epic.Ref, "origin/"), runner)
	if err != nil {
		return epicmerge.BranchHistory{}, err
	}
	if err := local.CheckPRs(ctx, o.WorkspaceRoot, main); err != nil {
		return epicmerge.BranchHistory{}, err
	}
	if err := confirmBranchTips(ctx, main, target, local); err != nil {
		return epicmerge.BranchHistory{}, err
	}
	fresh, err := readRunBranchHistory(o, epicID, runID)
	if err != nil {
		return epicmerge.BranchHistory{}, err
	}
	if !reflect.DeepEqual(local, fresh) {
		return epicmerge.BranchHistory{}, fmt.Errorf("epic branch history changed during GitHub observation; fetch and recheck the run")
	}
	return fresh, ctx.Err()
}

func readRunBranchHistory(o Options, epicID, runID string) (epicmerge.BranchHistory, error) {
	var history epicmerge.BranchHistory
	err := withWrite(o, func(w writeContext) (journal.Event, error) {
		run, err := epicrun.RequireCurrent(w.conn, o.WorkspaceRoot, epicID, runID)
		if err != nil {
			return journal.Event{}, err
		}
		main, err := policy.DefaultSource(o.WorkspaceRoot)
		if err != nil {
			return journal.Event{}, err
		}
		target, err := policy.ComparisonSource(o.WorkspaceRoot, run.Target())
		if err != nil {
			return journal.Event{}, err
		}
		history, err = epicmerge.CaptureBranchHistory(w.conn, o.WorkspaceRoot, run, main, target)
		return journal.Event{}, err
	})
	return history, err
}

func confirmBranchTips(ctx context.Context, main, target *github.Client, history epicmerge.BranchHistory) error {
	if err := main.RequireDefaultBranch(ctx, strings.TrimPrefix(history.Default.Ref, "origin/")); err != nil {
		return err
	}
	mainTip, err := main.DefaultTip(ctx)
	if err != nil {
		return err
	}
	if mainTip != history.Default.Commit {
		return fmt.Errorf("default branch tip changed to %s; fetch and recheck epic merge history", mainTip)
	}
	tip, err := target.DefaultTip(ctx)
	if err != nil {
		return err
	}
	if tip != history.Epic.Commit {
		return fmt.Errorf("epic branch tip changed to %s; fetch and recheck epic merge history", tip)
	}
	return nil
}
