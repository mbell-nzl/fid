package epicrun

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/validation"
)

// Update binds a main-to-epic update to its two original tips and Git's
// automatic merge result. For a landing fix, main is already incorporated
// and Tree is the reviewed epic base tree. Both repairs have durable work
// items outside the plan.
type Update struct {
	EpicID     string        `json:"epic_id"`
	Base       string        `json:"base"`
	Main       policy.Source `json:"main"`
	Tree       string        `json:"tree"`
	Conflicts  []string      `json:"conflicts"`
	RepairID   string        `json:"repair_id,omitempty"`
	Reason     string        `json:"reason"`
	LandingFix *LandingFix   `json:"landing_fix,omitempty"`
}

type Repair struct {
	Update
	RunID      string               `json:"run_id"`
	ApprovalID string               `json:"approval_id"`
	Actor      string               `json:"actor"`
	At         string               `json:"at"`
	CI         []github.WorkflowRun `json:"default_ci"`
}

const RepairTitle = "Repair the update from main"
const LandingFixTitle = "Fix the whole epic"

type LandingFix struct {
	PR       string              `json:"pr"`
	ReviewID string              `json:"review_id,omitempty"`
	Failure  *github.EpicFailure `json:"failure,omitempty"`
}

func (r Repair) Title() string {
	if r.LandingFix != nil {
		return LandingFixTitle
	}
	return RepairTitle
}

func (r Repair) LandingBinding() epicrecord.LandingBinding {
	return epicrecord.LandingBinding{EpicID: r.EpicID, RunID: r.RunID, ApprovalID: r.ApprovalID, Head: r.Base, Base: r.Main.Commit, Tree: r.Tree}
}

func (f LandingFix) Reason(repo github.Repository) string {
	var reasons []string
	if f.ReviewID != "" {
		reasons = append(reasons, "Whole-epic review "+f.ReviewID+" requests changes")
	}
	if f.Failure != nil {
		reasons = append(reasons, fmt.Sprintf("Landing draft CI failed %s at %s (attempt %d)", f.Failure.Check, f.Failure.JobURL(repo), f.Failure.Attempt))
	}
	return strings.Join(reasons, ". ")
}

func (u Update) ValidFor(run Permission) bool {
	reason, err := validation.NormalizeText("epic update reason", u.Reason, 4096)
	return err == nil && reason == u.Reason && u.EpicID == run.EpicID && u.Main.Ref == run.Base.Ref && u.Base != u.Main.Commit &&
		validCommit(u.Base) && validCommit(u.Main.Commit) && validCommit(u.Tree) &&
		u.Conflicts != nil && slices.IsSorted(u.Conflicts)
}

func validCommit(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	return strings.IndexFunc(value, func(c rune) bool { return !strings.ContainsRune("0123456789abcdef", c) }) == -1
}

func ReadRepair(q epicplan.Queryer, task string) (*Repair, error) {
	raw, err := epicrecord.ReadRepairJSON(q, task)
	if err != nil || raw == nil {
		return nil, err
	}
	var r Repair
	if err := json.Unmarshal([]byte(*raw), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func Repairs(q epicplan.Queryer, run string) ([]Repair, error) {
	var installed bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='epic_run_repairs' AND type='table')`).Scan(&installed); err != nil || !installed {
		return nil, err
	}
	rows, err := q.Query(`SELECT record_json FROM epic_run_repairs WHERE epic_run_id=? ORDER BY rowid`, run)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var repairs []Repair
	for rows.Next() {
		var raw string
		var r Repair
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
		repairs = append(repairs, r)
	}
	return repairs, rows.Err()
}

// OwnsTask includes work created by fid for this run, without changing the
// approved plan's membership or making that work eligible on withdrawal.
func (r Permission) OwnsTask(q epicplan.Queryer, task string) (bool, error) {
	if r.ContainsTask(task) {
		return true, nil
	}
	repair, err := ReadRepair(q, task)
	return repair != nil && repair.RunID == r.ID, err
}

// ActiveRepair returns the unfinished repair, including a stopped one. A
// counted update releases its reservation, but never completes a plan task.
func ActiveRepair(q epicplan.Queryer, run string) (*Repair, error) {
	repairs, err := Repairs(q, run)
	if err != nil {
		return nil, err
	}
	for _, repair := range repairs {
		var counted bool
		if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM epic_task_merge_attempts a JOIN epic_task_merge_observations o ON o.attempt_id=a.id WHERE a.task_id=? AND a.epic_run_id=? AND json_extract(o.record_json,'$.in_epic')=1)`, repair.RepairID, run).Scan(&counted); err != nil {
			return nil, err
		}
		if !counted {
			return &repair, nil
		}
	}
	return nil, nil
}

// RestrictedPlanDocument finds an approved document among the repair's
// actual edits or conflicts. Changes inherited unchanged from main are safe.
func RestrictedPlanDocument(run Permission, paths []string) string {
	for _, doc := range run.Plan.Snapshot.Documents.Files {
		if slices.Contains(paths, doc.Path) {
			return doc.Path
		}
	}
	return ""
}

func (r Repair) Validate(run Permission) error {
	if !r.ValidFor(run) || r.RepairID == "" || r.RunID != run.ID || r.ApprovalID != run.ApprovalID ||
		!strings.HasPrefix(r.Actor, "agent:") || !policy.Allows(r.Actor, policy.WorkSet) {
		return fmt.Errorf("invalid run repair identity or update")
	}
	repo, err := github.ParseOrigin("https://github.com/" + run.Repository)
	if err != nil {
		return err
	}
	if r.LandingFix != nil {
		pr, err := github.ParsePRURL(r.LandingFix.PR)
		if err != nil || !pr.Repository.Equal(repo) || (r.LandingFix.ReviewID == "" && r.LandingFix.Failure == nil) ||
			(r.LandingFix.Failure != nil && !r.LandingFix.Failure.Valid()) ||
			len(r.Conflicts) != 0 || r.Reason != r.LandingFix.Reason(repo) {
			return fmt.Errorf("invalid whole-epic fix source")
		}
	}
	return github.ValidateGreenCI(repo, strings.TrimPrefix(r.Main.Ref, "origin/"), r.Main.Commit, r.CI)
}

// TaskSlot prevents regular task work overtaking a pending main update or
// the repair of one. A withdrawn repair always retains its original target.
type UpdateBusy struct{ Message string }

func (e *UpdateBusy) Error() string { return e.Message }

func TaskSlot(q epicplan.Queryer, run, task string) error {
	repair, err := ActiveRepair(q, run)
	if err != nil {
		return err
	}
	if repair != nil && repair.RepairID != task {
		return &UpdateBusy{Message: fmt.Sprintf("run %s is waiting for update repair %s", run, repair.RepairID)}
	}
	var pending string
	err = q.QueryRow(`SELECT a.id FROM epic_task_merge_attempts a LEFT JOIN epic_task_merge_observations o ON o.attempt_id=a.id WHERE a.epic_run_id=? AND a.task_id IS NULL AND (o.id IS NULL OR json_extract(o.record_json,'$.in_epic') IS NOT 1) LIMIT 1`, run).Scan(&pending)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return &UpdateBusy{Message: fmt.Sprintf("run %s is waiting for update attempt %s", run, pending)}
}

// EpicRepairIDs includes repairs from earlier runs too, so a new run cannot
// make a builder or reviewer of the same epic appear independent.
func EpicRepairIDs(q epicplan.Queryer, epic string) ([]string, error) {
	var installed bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='epic_run_repairs' AND type='table')`).Scan(&installed); err != nil || !installed {
		return nil, err
	}
	rows, err := q.Query(`SELECT rr.id FROM epic_run_repairs rr JOIN epic_runs r ON r.id=rr.epic_run_id WHERE r.epic_id=? ORDER BY rr.rowid`, epic)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
