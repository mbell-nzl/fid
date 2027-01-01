package epicmerge

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// AdmitAttempt checks the ledger facts as they stood at the attempt. Git and
// GitHub observations are immutable attestations, as with ordinary merges.
func AdmitAttempt(q reviewrecord.Queryer, a Attempt) error {
	p := a.Permit
	r := p.Request
	if a.ID == "" || a.At == "" || a.Attribution != Attribution || a.Method != "merge" || !strings.HasPrefix(p.Actor, "agent:") || !policy.Allows(p.Actor, policy.WorkSet) || !r.Target.Valid() {
		return fmt.Errorf("invalid epic task merge attempt identity or attribution")
	}
	if !oid.MatchString(r.Base) || !oid.MatchString(r.Head) || !oid.MatchString(p.Tree) || !oid.MatchString(p.Default.Commit) {
		return fmt.Errorf("invalid epic task merge commit or tree")
	}
	if p.CleanUpdate() {
		return admitCleanUpdate(q, p)
	}
	if p.Binding.Base != r.Base || p.Binding.Head != r.Head || !digest.MatchString("sha256:"+p.Binding.Fingerprint) || !digest.MatchString(p.RollbackDigest) {
		return fmt.Errorf("invalid epic task merge comparison or rollback evidence")
	}
	run, err := epicrun.ValidateTaskTarget(q, p.TaskID, &r.Target)
	if err != nil {
		return err
	}
	if run == nil || run.ApprovalID != p.ApprovalID || run.Repository != p.Repository || run.Base.Ref != p.Default.Ref {
		return fmt.Errorf("epic task merge attempt differs from the current pre-approval")
	}
	if err := RequireNoAttempt(q, run.ID, p.TaskID); err != nil {
		return err
	}
	if err := requireAccountedBase(q, *run, r.Base); err != nil {
		return err
	}
	if err := validateRemoteEvidence(p, *run); err != nil {
		return err
	}
	repair, err := epicrun.ReadRepair(q, p.TaskID)
	if err != nil {
		return err
	}
	if repair != nil && (strings.TrimSpace(p.RepairResolution) == "" || checkrecord.BytesDigest([]byte(p.RepairResolution)) != p.RollbackDigest) {
		return fmt.Errorf("repair resolution report differs from the PR body")
	}
	if err := ValidateRepairPermit(p, repair); err != nil {
		return err
	}
	fp := fingerprint.Result{Algorithm: p.Binding.Algorithm, Fingerprint: p.Binding.Fingerprint, Base: r.Base, Head: r.Head}
	if err := reviewrecord.ValidateReviewFingerprint(q, p.TaskID, fp); err != nil {
		return err
	}
	s, err := doneeval.GatherReviews("", q, p.TaskID, &fp)
	if err != nil {
		return err
	}
	h := s.Handoff
	if h == nil || h.Validate() != nil || s.Task.Kind != "task" || s.Task.State != "in_review" || s.Task.Lane != p.Lane || h.Lane != p.Lane || s.Policy == nil || s.EffectiveLane() != p.CheckLane {
		return fmt.Errorf("epic merge attempt requires a current in-review hand-off and policy")
	}
	if h.ID != r.HandoffID || h.PR != r.PR || h.Base != r.Base || h.Head != r.Head || h.Tree != p.Tree || !h.Target.Equal(&r.Target) {
		return fmt.Errorf("epic task merge attempt differs from latest hand-off")
	}
	if err := CheckStops(q, p.TaskID, h.ID, h.HoldID); err != nil {
		return err
	}
	if len(p.TargetBlockedPaths) == 0 || !slices.IsSorted(p.TargetBlockedPaths) {
		return fmt.Errorf("epic merge attempt lacks recorded epic branch path restrictions")
	}
	paths := h.Paths()
	if repair != nil {
		paths = p.RepairPaths
		if !slices.Equal(paths, policy.PathsFromBytes(h.RepairPathBytes)) {
			return fmt.Errorf("repair paths differ from the hand-off")
		}
		if err := epicrun.ValidateRepairEvidence(repair, paths, h.Paths(), h.Tree); err != nil {
			return err
		}
		if err := VerifyRepairPaths(*run, *repair, paths); err != nil {
			return err
		}
	}
	if err := VerifyPaths(paths, run.ProtectedPaths, p.TargetBlockedPaths, *s.Policy, p.Policy); err != nil {
		return err
	}
	return validateCountingEvidence(q, p, s)
}

// ValidateCI checks the retained identity of a successful epic CI receipt.
func ValidateCI(ci github.EpicCI, tree string) error {
	if ci.RunID <= 0 || ci.Attempt <= 0 || ci.ArtifactID <= 0 || !oid.MatchString(ci.TestedCommit) || ci.Tree != tree || len(ci.CheckIDs) != len(github.EpicRequiredChecks()) {
		return fmt.Errorf("invalid epic merge CI receipt")
	}
	seen := map[int64]bool{}
	for _, id := range ci.CheckIDs {
		if id <= 0 || seen[id] {
			return fmt.Errorf("invalid epic merge CI check ID")
		}
		seen[id] = true
	}
	return nil
}

func validateCountingEvidence(q reviewrecord.Queryer, p Permit, s doneeval.Snapshot) error {
	waiver := ""
	if s.Waiver.State == "current" && s.Waiver.Decision != nil {
		waiver = s.Waiver.Decision.ID
	}
	if p.WaiverID != waiver {
		return fmt.Errorf("epic merge attempt waiver differs")
	}
	reviews, err := ApprovingReviews(q, s, p.Policy)
	if err != nil {
		return err
	}
	if !slices.Equal(reviews, p.ReviewIDs) {
		return fmt.Errorf("epic merge attempt review receipts differ")
	}
	checks, err := CountingChecks("", q, *s.Handoff, p.CheckLane, *s.Policy, p.Policy, false)
	if err != nil {
		return err
	}
	if !slices.Equal(checks, p.CheckIDs) {
		return fmt.Errorf("epic merge attempt check receipts differ")
	}
	return nil
}

// Reservation returns the revision and exact hand-off reservation that a
// matching observation may release. The return and takeover guards preserve
// that reservation after an attempt. If it still differs for any reason,
// the observation retains the fact without finishing the work.
func Reservation(q reviewrecord.Queryer, a Attempt) (int, string, error) {
	var revision int
	var hold string
	err := q.QueryRow(`SELECT i.revision,h.hold_id FROM issues i JOIN handoffs h ON h.id=? AND h.task_id=i.id
 JOIN holds b ON b.id=h.hold_id AND b.task_id=i.id JOIN epic_runs r ON r.id=? WHERE i.id=? AND (r.epic_id=i.parent_id OR EXISTS(SELECT 1 FROM epic_run_repairs rr WHERE rr.id=i.id AND rr.epic_run_id=r.id)) AND i.status='in_review' AND b.kept=1 AND b.ended_at IS NOT NULL AND b.end_reason='review'
 AND h.id=(SELECT id FROM handoffs WHERE task_id=i.id ORDER BY rowid DESC LIMIT 1)
 AND NOT EXISTS(SELECT 1 FROM questions WHERE task_id=i.id AND resolved_at IS NULL)`, a.Permit.Request.HandoffID, a.Permit.Request.Target.RunID, a.Permit.TaskID).Scan(&revision, &hold)
	return revision, hold, err
}
