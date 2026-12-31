package holdwork

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/project"
)

type handoffObservation struct {
	project project.Preview
	target  *epicrecord.TaskTarget
	pr      *github.PullRequest
}

func prepareHandoffObservation(o Options) (handoffObservation, error) {
	var observation handoffObservation
	if !policy.Allows(o.Actor, policy.WorkSet) {
		return observation, nil // The writer owns the authority refusal.
	}
	request, err := idempotencyRequest(o, "task.handoff")
	if err != nil {
		return observation, err
	}
	_, found, err := journal.ReadIdempotent(o.WorkspaceRoot, o.MigrationsFS, request)
	if err != nil || found {
		return observation, err
	}
	observation.project, err = project.PrepareObservation(o.WorkspaceRoot, true)
	if err != nil {
		return observation, err
	}
	conn, err := fiddb.Open(filepath.Join(config.LedgerDir(o.WorkspaceRoot), config.DatabaseFileName))
	if err != nil {
		return observation, err
	}
	defer func() { _ = conn.Close() }()
	hold, err := holds.CurrentByID(conn, o.HoldID)
	if errors.Is(err, sql.ErrNoRows) {
		return observation, nil // The writer validates ownership.
	}
	if err != nil {
		return observation, err
	}
	now := time.Now()
	if o.Clock != nil {
		now = o.Clock()
	}
	if !hold.Live(now) || hold.Actor != o.Actor || hold.WorktreeID != project.WorktreeID(o.WorkspaceRoot) {
		return observation, nil // A stale or foreign hold cannot request PR evidence.
	}
	run, err := epicrun.CurrentForTask(conn, o.WorkspaceRoot, hold.TaskID)
	if err != nil || run == nil {
		return observation, err
	}
	observation.target = run.Target()
	repair, err := epicrun.ReadRepair(conn, hold.TaskID)
	if err != nil {
		return observation, err
	}
	if err := epicmerge.RecreateRepairTree(o.WorkspaceRoot, repair); err != nil {
		return observation, err
	}
	pr, err := observeRunPR(o, run.Record)
	if err != nil {
		return observation, handoffTargetRefusal(hold.TaskID, fmt.Sprintf("PR must target %s: %v", run.Branch, err))
	}
	observation.pr = &pr
	return observation, nil
}

// Read the PR's actual GitHub base outside the write lock. An ordinary
// hand-off remains offline. Re-check the ledger's target under the lock.
func observeRunPR(o Options, run epicrun.Record) (github.PullRequest, error) {
	repo, err := github.ParseOrigin("https://github.com/" + run.Repository)
	if err != nil {
		return github.PullRequest{}, err
	}
	client, err := github.New(repo, run.Branch, o.Runner)
	if err != nil {
		return github.PullRequest{}, err
	}
	ctx := o.Context
	if ctx == nil {
		ctx = context.Background()
	}
	pr, err := client.PR(ctx, o.PR)
	if err != nil {
		return github.PullRequest{}, err
	}
	if err := client.RequireDefaultBranch(ctx, strings.TrimPrefix(run.Base.Ref, "origin/")); err != nil {
		return github.PullRequest{}, err
	}
	return pr, nil
}

func (o handoffObservation) requireTarget(task string, run *epicrun.Permission) error {
	if run == nil && o.target == nil {
		return nil
	}
	if run != nil && run.Target().Equal(o.target) && o.pr != nil {
		return nil
	}
	branch := "the default branch"
	if run != nil {
		branch = run.Branch
	} else if o.target != nil {
		branch = o.target.Branch
	}
	return handoffTargetRefusal(task, "task target changed during hand-off for "+branch+"; retry hand-off")
}

func handoffTargetRefusal(task, message string) error {
	return &Refusal{Code: "transition-not-permitted", TaskID: task, Message: message, Details: map[string]any{"from_state": "in_progress", "to_state": "in_review", "unsatisfied": []string{"epic-run-target"}}}
}
