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

func confirmOpenPR(root string, h handoffrecord.Record, e defaultconflict.Evidence, run github.Runner) error {
	ctx, cancel := context.WithTimeout(context.Background(), github.DefaultTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "remote", "get-url", "origin")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	origin, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("PR open state unavailable: read origin URL: %w", err)
	}
	repo, err := github.ParseOrigin(strings.TrimSpace(string(origin)))
	if err != nil {
		return fmt.Errorf("PR open state unavailable: %w", err)
	}
	client, err := github.New(repo, strings.TrimPrefix(e.DefaultRef, "origin/"), run)
	if err != nil {
		return fmt.Errorf("PR open state unavailable: %w", err)
	}
	pr, err := client.PR(ctx, h.PR)
	if err != nil {
		return fmt.Errorf("PR open state unavailable: %w", err)
	}
	if pr.State != "OPEN" || pr.HeadSHA != h.Head {
		return fmt.Errorf("PR %s is %s at head %s; need OPEN at hand-off head %s", h.PR, pr.State, pr.HeadSHA, h.Head)
	}
	return nil
}
