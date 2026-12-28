package next

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// Only claims in the kept builder worktree need live PR confirmation. Reads
// remain offline, and candidates at their update cap need no GitHub request.
func (c *reviewCandidate) confirmAssuredUpdate(conn reviewrecord.Queryer, options Options) error {
	s := c.observation.Snapshot
	if options.confirmPR == nil || c.conflict == nil || (s.Task.Lane != "assured" && s.Handoff.Lane != "assured") {
		return nil
	}
	if limit := c.observation.BehindLimit; limit != nil && limit.Reached() {
		return nil
	}
	hold, err := holds.CurrentByID(conn, s.Handoff.HoldID)
	if err != nil {
		return err
	}
	if !hold.InReview() || hold.WorktreeID != project.WorktreeID(options.WorkspaceRoot) {
		return nil
	}
	if err := options.confirmPR(*s.Handoff, c.conflict.Evidence); err != nil {
		c.conflict = nil
		c.observation.Conflict = nil
		c.observation.BehindLimit = nil
		c.unavailable = err.Error()
	}
	return nil
}

type updateTarget struct {
	repo   github.Repository
	branch string
}

func readUpdateTarget(root string) (updateTarget, error) {
	ctx, cancel := context.WithTimeout(context.Background(), github.DefaultTimeout)
	defer cancel()
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	origin, err := git("remote", "get-url", "origin")
	if err != nil {
		return updateTarget{}, fmt.Errorf("read origin URL: %w", err)
	}
	repo, err := github.ParseOrigin(origin)
	if err != nil {
		return updateTarget{}, err
	}
	push, err := git("remote", "get-url", "--push", "--all", "origin")
	if err != nil {
		return updateTarget{}, fmt.Errorf("read origin push URL: %w", err)
	}
	pushRepo, err := github.ParseOrigin(push)
	if err != nil || !repo.Equal(pushRepo) {
		return updateTarget{}, fmt.Errorf("origin must have one push URL in the PR repository")
	}
	branch, err := git("branch", "--show-current")
	if err != nil {
		return updateTarget{}, fmt.Errorf("read task branch: %w", err)
	}
	if branch == "" {
		return updateTarget{}, fmt.Errorf("task branch is detached")
	}
	return updateTarget{repo, branch}, nil
}

func confirmDraftPR(root string, h handoffrecord.Record, e defaultconflict.Evidence, run github.Runner) (updateTarget, error) {
	ctx, cancel := context.WithTimeout(context.Background(), github.DefaultTimeout)
	defer cancel()
	target, err := readUpdateTarget(root)
	if err != nil {
		return updateTarget{}, fmt.Errorf("PR open state unavailable: %w", err)
	}
	client, err := github.New(target.repo, strings.TrimPrefix(e.DefaultRef, "origin/"), run)
	if err != nil {
		return updateTarget{}, fmt.Errorf("PR open state unavailable: %w", err)
	}
	pr, err := client.PRWithDraft(ctx, h.PR)
	if err != nil {
		return updateTarget{}, fmt.Errorf("PR open state unavailable: %w", err)
	}
	if pr.State != "OPEN" || !*pr.Draft || pr.HeadSHA != h.Head {
		return updateTarget{}, fmt.Errorf("PR %s is %s at head %s; need OPEN and draft at hand-off head %s", h.PR, pr.State, pr.HeadSHA, h.Head)
	}
	if pr.CrossRepository || pr.HeadRef != target.branch || pr.HeadRef == pr.BaseRef {
		return updateTarget{}, fmt.Errorf("PR %s source branch must be the local task branch %s in origin", h.PR, target.branch)
	}
	return target, nil
}
