package status

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/next"
	"github.com/mbell-nzl/fid/internal/project"
)

func (result *Result) addWaiting(planned next.Result) {
	for _, q := range planned.Questions {
		action := fmt.Sprintf(`fid answer %s "<answer>" --actor human:<name>`, q.TaskID)
		result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: "waiting-for-you", Subject: &Subject{Type: "task", ID: q.TaskID}, Summary: q.TaskID + " is waiting for you: " + q.Text, NextAction: &action})
	}
}

func (result *Result) checkWorktrees(root string, planned next.Result) {
	for _, entry := range planned.Queue {
		if entry.Kept == nil {
			continue
		}
		worktree := entry.Kept.Worktree
		present, err := project.CheckKeptWorktree(root, worktree)
		if err != nil {
			result.Warnings = append(result.Warnings, Warning{Kind: "worktree-unverified", Summary: fmt.Sprintf("Couldn't check the worktree kept for %s: %s", entry.ID, worktree), NextAction: "look at " + worktree + ", then fid status", details: map[string]any{"task_id": entry.ID, "worktree": worktree}})
		} else if !present {
			action := fmt.Sprintf(`fid takeover %s --actor human:<name> --reason "<why>"`, entry.ID)
			summary := fmt.Sprintf("%s is kept for a worktree that no longer exists: %s", entry.ID, worktree)
			if receipt := result.epicMerges[entry.ID]; receipt != nil && (receipt.Observation == nil || receipt.Observation.State != "CLOSED") {
				summary += ". Reconcile epic merge attempt " + receipt.Attempt.ID + " before takeover"
				action = "fid show " + entry.ID
			}
			result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: "worktree-missing", Subject: &Subject{Type: "task", ID: entry.ID}, Summary: summary, NextAction: &action})
			continue
		}
		if hold := entry.Working; hold != nil && hold.Lapsed && entry.StatusCategory == "started" && entry.Kept.Mode == "interrupted" {
			// The hold reader already validated this RFC 3339 timestamp.
			lapsed, _ := time.Parse(time.RFC3339, hold.ExpiresAt)
			action := fmt.Sprintf(`fid takeover %s --actor human:<name> --reason "<why>"`, entry.ID)
			summary := fmt.Sprintf("%s stopped: %s's hold lapsed at %s without a park, in %s", entry.ID, hold.Actor, lapsed.In(result.GeneratedAt.Location()).Format("2006-01-02 15:04"), filepath.Base(worktree))
			result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: "hold-lapsed", Subject: &Subject{Type: "task", ID: entry.ID}, Summary: summary, NextAction: &action})
		}
	}
}

func (result *Result) addClosableEpics(overview issues.Overview) {
	awaitingApproval := map[string]bool{}
	for _, item := range result.NeedsYou {
		if item.Kind == "epic-approval" && item.Subject != nil {
			awaitingApproval[item.Subject.ID] = true
		}
	}
	for _, id := range overview.ClosableEpics {
		if awaitingApproval[id] {
			continue
		}
		action := fmt.Sprintf(`fid done %s --actor human:<name> --reason "<why>"`, id)
		result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: "epic-ready-to-close", Subject: &Subject{Type: "epic", ID: id}, Summary: id + " has no open tasks and is ready to close", NextAction: &action})
	}
}
