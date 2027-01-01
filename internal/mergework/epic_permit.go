package mergework

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/policy"
)

// EpicMergeRequest and EpicMergePermit retain the exact proposal and its evidence.
type EpicMergeRequest = epicmerge.Request
type EpicMergePermit = epicmerge.Permit

// PrepareEpicMerge checks a proposed merge with fresh ledger and GitHub facts.
// The ledger is checked again after network I/O, without holding its write
// lock over any remote observation.
func PrepareEpicMerge(ctx context.Context, o Options, request EpicMergeRequest, runner github.Runner) (EpicMergePermit, error) {
	snapshot, err := prepareEpicMerge(ctx, o, request, runner)
	return snapshot.Permit, err
}

func prepareEpicMerge(ctx context.Context, o Options, request EpicMergeRequest, runner github.Runner) (epicMergeSnapshot, error) {
	if err := epicrun.RequireEnabled(); err != nil {
		return epicMergeSnapshot{}, err
	}
	if !strings.HasPrefix(o.Actor, "agent:") || !policy.Allows(o.Actor, policy.WorkSet) {
		return epicMergeSnapshot{}, fmt.Errorf("epic merge permission requires an agent work actor")
	}
	if err := recreateRepairTree(o); err != nil {
		return epicMergeSnapshot{}, err
	}
	local, err := readEpicMerge(o, request)
	if err != nil {
		return epicMergeSnapshot{}, recordLocalEpicStop(ctx, o, local.History, err, "merge.epic-record", runner)
	}
	if err := local.History.AccountMain(o.WorkspaceRoot); err != nil {
		return epicMergeSnapshot{}, recordLocalEpicStop(ctx, o, local.History, err, "merge.epic-record", runner)
	}
	remote, err := observeEpicMerge(ctx, o.WorkspaceRoot, local, runner)
	if err != nil {
		return epicMergeSnapshot{}, recordEpicStop(o, local.History, err, "merge.epic-record")
	}
	fresh, err := readEpicMerge(o, request)
	if err != nil {
		return epicMergeSnapshot{}, recordLocalEpicStop(ctx, o, fresh.History, err, "merge.epic-record", runner)
	}
	if !reflect.DeepEqual(local, fresh) {
		return epicMergeSnapshot{}, fmt.Errorf("epic merge evidence changed during GitHub observation")
	}
	fresh.Permit.CI, fresh.Permit.RollbackDigest, fresh.Permit.DefaultCI = remote.CI, remote.RollbackDigest, remote.DefaultCI
	fresh.Permit.RepairResolution = remote.RepairResolution
	fresh.Permit.UpdateCI = remote.UpdateCI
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
	fresh, err := recheckEpicMerge(ctx, o, permit, runner)
	if err != nil {
		return err
	}
	if attempt == nil {
		return fmt.Errorf("epic merge requires an attempt operation")
	}
	return attempt(fresh.Permit)
}

func recheckEpicMerge(ctx context.Context, o Options, permit EpicMergePermit, runner github.Runner) (epicMergeSnapshot, error) {
	fresh, err := prepareEpicMerge(ctx, o, permit.Request, runner)
	if err != nil {
		return epicMergeSnapshot{}, err
	}
	if !reflect.DeepEqual(permit, fresh.Permit) {
		return epicMergeSnapshot{}, fmt.Errorf("epic merge permission changed; obtain a new permit")
	}
	if err := ctx.Err(); err != nil {
		return epicMergeSnapshot{}, err
	}
	return fresh, nil
}

func observeEpicMerge(ctx context.Context, root string, local epicMergeSnapshot, runner github.Runner) (EpicMergePermit, error) {
	p := local.Permit
	repository, err := github.ParseOrigin("https://github.com/" + p.Repository)
	if err != nil {
		return EpicMergePermit{}, err
	}
	defaultBranch := strings.TrimPrefix(p.Default.Ref, "origin/")
	main, err := github.New(repository, defaultBranch, runner)
	if err != nil {
		return EpicMergePermit{}, err
	}
	target, err := github.New(repository, p.Request.Target.Branch, runner)
	if err != nil {
		return EpicMergePermit{}, err
	}
	if err := main.RequireDefaultBranch(ctx, defaultBranch); err != nil {
		return EpicMergePermit{}, err
	}
	if err := local.History.CheckPRs(ctx, root, main); err != nil {
		return EpicMergePermit{}, err
	}
	pr, err := readExactEpicPR(ctx, root, target, local)
	if err != nil {
		return EpicMergePermit{}, err
	}
	if pr.HeadSHA != p.Request.Head || pr.BaseSHA != p.Request.Base {
		return EpicMergePermit{}, fmt.Errorf("PR head or base differs from proposed epic merge")
	}
	if p.Lane == "assured" && !doneeval.HasRollback(pr.Body) {
		return EpicMergePermit{}, fmt.Errorf("assured epic merge requires a Rollback section")
	}
	for _, branch := range []*github.Client{main, target} {
		if err := branch.RequireEpicRules(ctx); err != nil {
			return EpicMergePermit{}, err
		}
	}
	mainTip, err := main.DefaultTip(ctx)
	if err != nil {
		return EpicMergePermit{}, err
	}
	if mainTip != p.Default.Commit {
		return EpicMergePermit{}, fmt.Errorf("default branch tip changed to %s; fetch and recheck epic merge history", mainTip)
	}
	mainCI, err := main.DefaultCommitCI(ctx, p.Default.Commit)
	if err != nil {
		return EpicMergePermit{}, err
	}
	if p.Update != nil && p.Update.Main != p.Default {
		sourceCI, err := main.DefaultCommitCI(ctx, p.Update.Main.Commit)
		if err != nil {
			return EpicMergePermit{}, err
		}
		p.UpdateCI = sourceCI.Runs
	}
	ci, err := target.EpicPRCI(ctx, pr, p.Tree, p.RequiredGitHubChecks)
	if err != nil {
		return EpicMergePermit{}, err
	}
	if err := confirmEpicEndpoints(ctx, root, main, target, local, pr); err != nil {
		return EpicMergePermit{}, err
	}
	p.CI, p.RollbackDigest, p.DefaultCI = ci, checkrecord.BytesDigest([]byte(pr.Body)), mainCI.Runs
	if p.Update != nil && p.Update.RepairID != "" {
		p.RepairResolution = pr.Body
	}
	return p, nil
}

// An exact PR read can observe a violation that the earlier history scan
// never saw. Account for those same validated facts before returning a
// permission refusal; a fresh read might already show a repaired PR.
func readExactEpicPR(ctx context.Context, root string, target *github.Client, local epicMergeSnapshot) (github.PullRequest, error) {
	p := local.Permit
	pr, err := target.EpicPR(ctx, p.Request.PR)
	if pr.Number != 0 {
		subject := p.TaskID
		if p.CleanUpdate() {
			subject = p.Update.EpicID
		}
		if historyErr := local.History.CheckObservedPR(root, subject, p.Request.PR, true, pr); historyErr != nil {
			return github.PullRequest{}, historyErr
		}
	}
	return pr, err
}

func confirmEpicEndpoints(ctx context.Context, root string, main, target *github.Client, local epicMergeSnapshot, pr github.PullRequest) error {
	if err := local.History.CheckPRs(ctx, root, main); err != nil {
		return err
	}
	if err := confirmBranchTips(ctx, main, target, local.History); err != nil {
		return err
	}
	fresh, err := readExactEpicPR(ctx, root, target, local)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(pr, fresh) {
		return fmt.Errorf("pull request changed during epic merge observation")
	}
	return nil
}
