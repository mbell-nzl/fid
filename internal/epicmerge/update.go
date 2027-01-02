package epicmerge

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// UpdateSlot requires a boundary between tasks. Receipts, rather than a
// worktree's checkout or the loop's queue snapshot, establish that boundary.
func UpdateSlot(q reviewrecord.Queryer, run epicrun.Permission) (bool, error) {
	stop, err := mergerecord.ActiveStop(q)
	if err != nil {
		return false, err
	}
	if stop != "" {
		return false, fmt.Errorf("automatic merges stopped by %s", stop)
	}
	if err := RequireNoAttempt(q, run.ID, ""); err != nil {
		return false, err
	}
	repair, err := epicrun.ActiveRepair(q, run.ID)
	if err != nil {
		return false, err
	}
	if repair != nil {
		return false, &epicrun.UpdateBusy{Message: fmt.Sprintf("epic update repair %s must finish first", repair.RepairID)}
	}
	finished := true
	for _, member := range run.Plan.Snapshot.Tasks {
		if member.Kind != "task" {
			continue
		}
		var status string
		var held bool
		if err := q.QueryRow(`SELECT status,EXISTS(SELECT 1 FROM holds h WHERE h.task_id=i.id AND (h.ended_at IS NULL OR h.kept=1)) FROM issues i WHERE id=?`, member.ID).Scan(&status, &held); err != nil {
			return false, err
		}
		if held || status == "in_progress" || status == "in_review" {
			return false, &epicrun.UpdateBusy{Message: fmt.Sprintf("epic update must wait for task %s", member.ID)}
		}
		if status != "done" && status != "cancelled" {
			counted, err := InRun(q, run.ID, member.ID)
			if err != nil {
				return false, err
			}
			finished = finished && counted
		}
	}
	return finished, nil
}

// AdmitRepair checks the recorded update before fid may create its work item.
func AdmitRepair(q reviewrecord.Queryer, r epicrun.Repair) error {
	run, err := epicrun.ValidateRecordedApproval(q, r.EpicID, r.RunID, r.ApprovalID)
	if err != nil {
		return err
	}
	if err := r.Validate(run); err != nil {
		return err
	}
	if len(r.Conflicts) != 0 {
		if err := VerifyRepairPaths(run, r, r.Conflicts); err != nil {
			return err
		}
		if err := VerifyPaths(r.Conflicts, run.ProtectedPaths, nil, policy.Effective{}, policy.Effective{}); err != nil {
			return err
		}
	}
	if r.LandingFix != nil {
		if _, err := AdmitLanding(q, r.LandingBinding()); err != nil {
			return err
		}
		if automaticLandingReturn(r) {
			return admitLandingRework(q, run)
		}
		return nil
	}
	if _, err := UpdateSlot(q, run); err != nil {
		return err
	}
	if err := requireAccountedBase(q, run, r.Base); err != nil {
		return err
	}
	return nil
}

func (p Permit) CleanUpdate() bool {
	return p.Update != nil && p.Update.RepairID == ""
}

func admitCleanUpdate(q reviewrecord.Queryer, p Permit) error {
	u := p.Update
	r := p.Request
	run, err := epicrun.ValidateRecordedApproval(q, u.EpicID, r.Target.RunID, p.ApprovalID)
	if err != nil {
		return err
	}
	if p.TaskID != "" || r.HandoffID != "" || !u.ValidFor(run) || u.LandingFix != nil || len(u.Conflicts) != 0 || u.Base != r.Base ||
		u.Main != p.Default || u.Tree != p.Tree || !run.Target().Equal(&r.Target) || p.Repository != run.Repository ||
		p.Lane != "" || p.CheckLane != "" || p.WaiverID != "" || len(p.ReviewIDs) != 0 || len(p.CheckIDs) != 0 ||
		len(p.RepairPaths) != 0 || p.RepairResolution != "" || len(p.UpdateCI) != 0 ||
		p.Binding != (reviewrecord.Binding{}) || !digest.MatchString(p.RollbackDigest) {
		return fmt.Errorf("clean epic update differs from its recorded merge evidence")
	}
	if _, err := UpdateSlot(q, run); err != nil {
		return err
	}
	if err := requireAccountedBase(q, run, r.Base); err != nil {
		return err
	}
	return validateRemoteEvidence(p, run)
}

func validateRemoteEvidence(p Permit, run epicrun.Permission) error {
	pr, err := github.ParsePRURL(p.Request.PR)
	if err != nil || pr.Repository.String() != p.Repository {
		return fmt.Errorf("epic merge PR differs from run repository")
	}
	if err := p.Policy.ValidateRecorded(); err != nil {
		return err
	}
	if p.PolicyDigest != p.Policy.Digest() || !slices.Equal(p.RequiredGitHubChecks, p.Policy.RequiredGitHubChecks) ||
		len(p.RequiredGitHubChecks) == 0 || !slices.Equal(p.Policy.EpicProtectedPaths, run.ProtectedPaths) {
		return fmt.Errorf("epic merge attempt differs from recorded policy")
	}
	if err := github.ValidateGreenCI(pr.Repository, strings.TrimPrefix(p.Default.Ref, "origin/"), p.Default.Commit, p.DefaultCI); err != nil {
		return err
	}
	if p.Update != nil && p.Update.Main != p.Default {
		if err := github.ValidateGreenCI(pr.Repository, strings.TrimPrefix(p.Update.Main.Ref, "origin/"), p.Update.Main.Commit, p.UpdateCI); err != nil {
			return err
		}
	} else if len(p.UpdateCI) != 0 {
		return fmt.Errorf("unexpected separate update-source CI evidence")
	}
	return ValidateCI(p.CI, p.Tree)
}

func ValidateRepairPermit(p Permit, repair *epicrun.Repair) error {
	if repair == nil {
		if p.Update != nil || len(p.RepairPaths) != 0 || p.RepairResolution != "" || len(p.UpdateCI) != 0 {
			return fmt.Errorf("ordinary epic task cannot claim update evidence")
		}
		return nil
	}
	if p.Update == nil || !reflect.DeepEqual(*p.Update, repair.Update) || p.Request.Base != repair.Base ||
		p.Lane != "assured" {
		return fmt.Errorf("epic update repair requires its pinned update and all Assured gates")
	}
	return nil
}

// VerifyRepairPaths binds the recorded scope to the conflict paths and
// protects every document that gives the approved plan its meaning.
func VerifyRepairPaths(run epicrun.Permission, repair epicrun.Repair, paths []string) error {
	if !slices.IsSorted(paths) {
		return fmt.Errorf("repair paths must be sorted")
	}
	for _, conflict := range repair.Conflicts {
		if !slices.Contains(paths, conflict) {
			return fmt.Errorf("repair omits conflicting path %q", conflict)
		}
	}
	if doc := epicrun.RestrictedPlanDocument(run, paths); doc != "" {
		return fmt.Errorf("epic update repair changes approved plan document %q", doc)
	}
	return nil
}
