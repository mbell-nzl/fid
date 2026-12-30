package mergework

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// EpicMergeRequest names the exact hand-off the caller proposes to merge.
// The ledger, never the caller, establishes the run and its target.
type EpicMergeRequest struct {
	HandoffID, PR, Head, Base string
	Target                    epicrecord.TaskTarget
}

// EpicMergePermit is an observation of permission for one exact merge. It is
// deliberately separate from the ordinary automatic merge intent. The caller
// must recheck it immediately before recording and sending the merge attempt.
// Neither observing permission nor rechecking it changes the ledger.
type EpicMergePermit struct {
	Request              EpicMergeRequest
	TaskID, Actor        string
	ApprovalID           string
	Repository, Tree     string
	Default              policy.Source
	PolicyDigest         string
	Binding              reviewrecord.Binding
	Lane, CheckLane      string
	WaiverID             string
	ReviewIDs, CheckIDs  []string
	RequiredGitHubChecks []string
	RollbackDigest       string
	CI                   github.EpicCI
}

// PrepareEpicMerge checks a proposed merge with fresh ledger and GitHub facts.
// The ledger is checked again after network I/O, without holding its write
// lock over any remote observation.
func PrepareEpicMerge(ctx context.Context, o Options, request EpicMergeRequest, runner github.Runner) (EpicMergePermit, error) {
	if err := epicrun.RequireEnabled(); err != nil {
		return EpicMergePermit{}, err
	}
	if !strings.HasPrefix(o.Actor, "agent:") || !policy.Allows(o.Actor, policy.WorkSet) {
		return EpicMergePermit{}, fmt.Errorf("epic merge permission requires an agent work actor")
	}
	local, err := readEpicMerge(o, request)
	if err != nil {
		return EpicMergePermit{}, err
	}
	ci, rollback, err := observeEpicMerge(ctx, local, runner)
	if err != nil {
		return EpicMergePermit{}, err
	}
	fresh, err := readEpicMerge(o, request)
	if err != nil {
		return EpicMergePermit{}, err
	}
	if !reflect.DeepEqual(local, fresh) {
		return EpicMergePermit{}, fmt.Errorf("epic merge evidence changed during GitHub observation")
	}
	fresh.CI, fresh.RollbackDigest = ci, rollback
	return fresh, nil
}

// RecheckEpicMerge is the final permission gate. Re-read every condition, even
// CI and branch protection, and compare the exact observation to the earlier
// permit. Only then invoke the caller's attempt operation, which must record
// the attempt under a lock that also checks the local permission, then send
// the exact-head merge to GitHub. GitHub's strict base protection and the
// subsequent observation of parents and tree remain
// necessary because no GitHub read is atomic with its merge API.
func RecheckEpicMerge(ctx context.Context, o Options, permit EpicMergePermit, runner github.Runner, attempt func(EpicMergePermit) error) error {
	fresh, err := PrepareEpicMerge(ctx, o, permit.Request, runner)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(permit, fresh) {
		return fmt.Errorf("epic merge permission changed; obtain a new permit")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if attempt == nil {
		return fmt.Errorf("epic merge requires an attempt operation")
	}
	return attempt(fresh)
}

func observeEpicMerge(ctx context.Context, p EpicMergePermit, runner github.Runner) (github.EpicCI, string, error) {
	repository, err := github.ParseOrigin("https://github.com/" + p.Repository)
	if err != nil {
		return github.EpicCI{}, "", err
	}
	defaultBranch := strings.TrimPrefix(p.Default.Ref, "origin/")
	main, err := github.New(repository, defaultBranch, runner)
	if err != nil {
		return github.EpicCI{}, "", err
	}
	target, err := github.New(repository, p.Request.Target.Branch, runner)
	if err != nil {
		return github.EpicCI{}, "", err
	}
	if err := main.RequireDefaultBranch(ctx, defaultBranch); err != nil {
		return github.EpicCI{}, "", err
	}
	pr, err := target.EpicPR(ctx, p.Request.PR)
	if err != nil {
		return github.EpicCI{}, "", err
	}
	if pr.HeadSHA != p.Request.Head || pr.BaseSHA != p.Request.Base {
		return github.EpicCI{}, "", fmt.Errorf("PR head or base differs from proposed epic merge")
	}
	if p.Lane == "assured" && !doneeval.HasRollback(pr.Body) {
		return github.EpicCI{}, "", fmt.Errorf("assured epic merge requires a Rollback section")
	}
	for _, branch := range []*github.Client{main, target} {
		if err := branch.RequireEpicRules(ctx); err != nil {
			return github.EpicCI{}, "", err
		}
	}
	if _, err := main.DefaultCommitCI(ctx, p.Default.Commit); err != nil {
		return github.EpicCI{}, "", err
	}
	ci, err := target.EpicPRCI(ctx, pr, p.Tree, p.RequiredGitHubChecks)
	if err != nil {
		return github.EpicCI{}, "", err
	}
	if err := confirmEpicEndpoints(ctx, main, target, p, pr); err != nil {
		return github.EpicCI{}, "", err
	}
	return ci, checkrecord.BytesDigest([]byte(pr.Body)), nil
}

func confirmEpicEndpoints(ctx context.Context, main, target *github.Client, p EpicMergePermit, pr github.PullRequest) error {
	if err := main.RequireDefaultBranch(ctx, strings.TrimPrefix(p.Default.Ref, "origin/")); err != nil {
		return err
	}
	mainTip, err := main.DefaultTip(ctx)
	if err != nil {
		return err
	}
	if mainTip != p.Default.Commit {
		return fmt.Errorf("default branch tip changed; fetch and recheck epic merge")
	}
	tip, err := target.DefaultTip(ctx)
	if err != nil {
		return err
	}
	if tip != p.Request.Base {
		return fmt.Errorf("epic branch tip changed; fetch and recheck epic merge")
	}
	fresh, err := target.EpicPR(ctx, p.Request.PR)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(pr, fresh) {
		return fmt.Errorf("pull request changed during epic merge observation")
	}
	return nil
}
