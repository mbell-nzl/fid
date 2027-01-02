package mergework

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/policysnapshot"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/mbell-nzl/fid/internal/validation"
)

type UpdateRequest struct {
	Early      string
	Repair     bool
	Base, Main string
}

type UpdatePlan struct {
	State          string          `json:"state"`
	RequiredChecks []string        `json:"required_checks,omitempty"`
	Update         *epicrun.Update `json:"update,omitempty"`
}

type updateSnapshot struct {
	Run      epicrun.Permission
	History  epicmerge.BranchHistory
	Policy   policy.Effective
	Finished bool
	Local    string
}

func readUpdateSnapshot(o Options, epic, runID string) (updateSnapshot, error) {
	var s updateSnapshot
	err := withWrite(o, func(w writeContext) (journal.Event, error) {
		var err error
		s, err = captureUpdate(o, w, epic, runID)
		return journal.Event{}, err
	})
	return s, err
}

func captureUpdate(o Options, w writeContext, epic, runID string) (updateSnapshot, error) {
	var s updateSnapshot
	run, err := epicrun.RequireCurrent(w.conn, o.WorkspaceRoot, epic, runID)
	if err != nil {
		return s, err
	}
	finished, err := epicmerge.UpdateSlot(w.conn, run)
	if err != nil {
		return s, err
	}
	loaded, err := policy.Load(o.WorkspaceRoot)
	if err != nil {
		return s, err
	}
	if len(loaded.Effective.RequiredGitHubChecks) == 0 {
		return s, fmt.Errorf("GitHub checks are not configured")
	}
	target, err := policy.ComparisonSource(o.WorkspaceRoot, run.Target())
	if err != nil {
		return s, err
	}
	history, err := epicmerge.CaptureBranchHistory(w.conn, o.WorkspaceRoot, run, loaded.Source, target)
	if err != nil {
		s.History = history
		return s, err
	}
	local, err := project.LocalState(o.WorkspaceRoot, target.Commit, loaded.Source.Commit)
	return updateSnapshot{Run: run, History: history, Policy: loaded.Effective, Finished: finished, Local: local}, err
}

func updateActor(o Options) error {
	if err := epicrun.RequireEnabled(); err != nil {
		return err
	}
	if !strings.HasPrefix(o.Actor, "agent:") || !policy.Allows(o.Actor, policy.WorkSet) {
		return fmt.Errorf("epic update requires an agent work actor")
	}
	return nil
}

func inspectUpdate(o Options, s updateSnapshot, early string) (UpdatePlan, error) {
	h := s.History
	needed, err := epicmerge.UpdateNeeded(o.WorkspaceRoot, h.Epic.Commit, h.Default.Commit)
	if err != nil || !needed {
		return UpdatePlan{State: "current"}, err
	}
	tree, err := epicmerge.InspectUpdateTree(o.WorkspaceRoot, h.Epic.Commit, h.Default.Commit)
	if err != nil {
		return UpdatePlan{}, err
	}
	reason := strings.TrimSpace(early)
	if reason != "" {
		reason, err = validation.NormalizeText("epic update reason", reason, 4096)
		if err != nil {
			return UpdatePlan{}, err
		}
	}
	if len(tree.Conflicts) != 0 {
		reason = "Git reports conflicts bringing main into the epic"
	} else if reason == "" {
		if !s.Finished {
			return UpdatePlan{State: "not-due"}, nil
		}
		reason = "all planned tasks are in the epic"
	}
	u := &epicrun.Update{EpicID: s.Run.EpicID, Base: h.Epic.Commit, Main: h.Default, Tree: tree.Tree, Conflicts: tree.Conflicts, Reason: reason}
	return UpdatePlan{State: "clean", Update: u, RequiredChecks: slices.Clone(s.Policy.RequiredGitHubChecks)}, nil
}

// PlanEpicUpdateForWork is the loop-facing update operation. Confirmed stop
// observations must survive even if the loop never reaches its next verify.
func PlanEpicUpdateForWork(ctx context.Context, o Options, epic, runID string, request UpdateRequest, runner github.Runner) (UpdatePlan, error) {
	o.recordRunStops = true
	return PlanEpicUpdate(ctx, o, epic, runID, request, runner)
}

// PlanEpicUpdate inspects an idle run between tasks. A conflicting update
// creates one run-owned repair under the same pre-approval. An explicit
// reason can request an earlier update or an edit (for example, a collision
// between independently numbered migrations).
func PlanEpicUpdate(ctx context.Context, o Options, epic, runID string, request UpdateRequest, runner github.Runner) (UpdatePlan, error) {
	if err := updateActor(o); err != nil {
		return UpdatePlan{}, err
	}
	if request.Repair && (request.Base == "" || request.Main == "" || strings.TrimSpace(request.Early) == "") {
		return UpdatePlan{}, fmt.Errorf("a repair request requires its reason and both inspected tips")
	}
	if !request.Repair && (request.Base != "" || request.Main != "") {
		return UpdatePlan{}, fmt.Errorf("inspected tips are only needed for a repair request")
	}
	s, err := readUpdateSnapshot(o, epic, runID)
	if err != nil {
		var busy *epicrun.UpdateBusy
		if errors.As(err, &busy) {
			return UpdatePlan{State: "busy"}, nil
		}
		return UpdatePlan{}, recordLocalEpicStop(ctx, o, s.History, err, "merge.epic-update", runner)
	}
	plan, err := inspectUpdate(o, s, request.Early)
	if err != nil || plan.Update == nil {
		return plan, err
	}
	if request.Repair && (strings.TrimSpace(request.Early) == "" || request.Base != plan.Update.Base || request.Main != plan.Update.Main.Commit) {
		return UpdatePlan{}, fmt.Errorf("an update requiring edits needs its reason and exact inspected tips")
	}
	ci, err := verifyUpdateSource(ctx, o, s, "merge.epic-update", runner)
	if err != nil {
		var waiting *github.EpicCIWaiting
		if errors.As(err, &waiting) {
			return UpdatePlan{State: "waiting"}, nil
		}
		return UpdatePlan{}, err
	}
	if len(plan.Update.Conflicts) == 0 && !request.Repair {
		fresh, err := readUpdateSnapshot(o, epic, runID)
		if err != nil {
			return UpdatePlan{}, recordLocalEpicStop(ctx, o, fresh.History, err, "merge.epic-update", runner)
		}
		if !reflect.DeepEqual(s, fresh) {
			return UpdatePlan{}, fmt.Errorf("epic update changed during inspection")
		}
		return plan, nil
	}
	return recordUpdateRepair(ctx, o, s, *plan.Update, ci, runner)
}

func verifyUpdateSource(ctx context.Context, o Options, s updateSnapshot, command string, runner github.Runner) ([]github.WorkflowRun, error) {
	h := s.History
	if err := h.AccountMain(o.WorkspaceRoot); err != nil {
		return nil, recordLocalEpicStop(ctx, o, h, err, command, runner)
	}
	repo, err := github.ParseOrigin("https://github.com/" + h.Repository)
	if err != nil {
		return nil, err
	}
	main, err := github.New(repo, strings.TrimPrefix(h.Default.Ref, "origin/"), runner)
	if err != nil {
		return nil, err
	}
	epic, err := github.New(repo, s.Run.Branch, runner)
	if err != nil {
		return nil, err
	}
	if err := h.CheckPRs(ctx, o.WorkspaceRoot, main); err != nil {
		return nil, recordEpicStop(o, h, err, command)
	}
	for _, branch := range []*github.Client{main, epic} {
		if err := branch.RequireEpicRules(ctx); err != nil {
			return nil, err
		}
	}
	if err := confirmBranchTips(ctx, main, epic, h); err != nil {
		return nil, err
	}
	ci, err := main.DefaultCommitCI(ctx, h.Default.Commit)
	if err != nil {
		return nil, recordEpicStop(o, h, err, command)
	}
	if err := confirmBranchTips(ctx, main, epic, h); err != nil {
		return nil, err
	}
	return ci.Runs, nil
}

func recordUpdateRepair(ctx context.Context, o Options, s updateSnapshot, update epicrun.Update, ci []github.WorkflowRun, runner github.Runner) (UpdatePlan, error) {
	// A conflict in a protected path cannot be resolved under pre-approval.
	blocked, err := policy.EpicBlockedPathsAt(o.WorkspaceRoot, s.History.Epic)
	if err != nil {
		return UpdatePlan{}, err
	}
	if len(update.Conflicts) != 0 {
		conflict := epicrun.UpdateConflict{Tree: update.Tree, PathBytes: policy.PathBytes(update.Conflicts),
			BlockedPaths: policy.JoinEpicPaths(blocked, s.Policy.EpicBlockedPaths())}
		reason, err := conflict.Problem(s.Run)
		if err != nil {
			return UpdatePlan{}, err
		}
		if reason != "" {
			h := s.History
			stop := epicrun.ObservedStop{RunID: h.RunID, ApprovalID: h.ApprovalID, Repository: h.Repository,
				Default: h.Default, Epic: h.Epic, Kind: epicrun.RestrictedUpdate, Reason: reason, Conflict: &conflict, Actor: o.Actor}
			return UpdatePlan{}, appendEpicStop(o, h, stop, fmt.Errorf("%s", reason), "merge.epic-update", true)
		}
	}
	command := "merge.epic-update"
	if update.LandingFix != nil {
		command = "merge.epic-landing"
	}
	var failedHistory epicmerge.BranchHistory
	err = withWrite(o, func(w writeContext) (journal.Event, error) {
		fresh, err := captureUpdate(o, w, s.Run.EpicID, s.Run.ID)
		if err != nil {
			failedHistory = fresh.History
			return journal.Event{}, err
		}
		if !reflect.DeepEqual(s, fresh) {
			return journal.Event{}, fmt.Errorf("epic update changed before repair creation")
		}
		if update.LandingFix != nil {
			// Replay must use the same default policy as the live admission,
			// even when draft CI failed before any green landing CI receipt.
			loaded := policy.Loaded{Source: fresh.History.Default, Effective: fresh.Policy}
			if err := policysnapshot.Ensure(w.lock, w.conn, loaded, w.now); err != nil {
				return journal.Event{}, err
			}
		}
		cfg, err := config.ReadProjectConfig(filepath.Join(config.LedgerDir(o.WorkspaceRoot), config.ConfigFileName))
		if err != nil {
			return journal.Event{}, err
		}
		update.RepairID, err = w.id(cfg.IssuePrefix, "issues")
		if err != nil {
			return journal.Event{}, err
		}
		r := epicrun.Repair{Update: update, RunID: s.Run.ID, ApprovalID: s.Run.ApprovalID, Actor: o.Actor, At: w.at, CI: ci}
		effects, err := journal.EpicRepairEffects(r)
		if err != nil {
			return journal.Event{}, err
		}
		family := journal.EpicRepairEventFamily(r)
		return journal.Event{EventType: family, CommandName: family, Aggregate: journal.Aggregate{Type: "epic-repair", ID: r.RepairID}, Effects: effects}, nil
	})
	if err != nil {
		return UpdatePlan{}, recordLocalEpicStop(ctx, o, failedHistory, err, command, runner)
	}
	return UpdatePlan{State: "repair", Update: &update}, nil
}
