package epicrun

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/policy"
)

// Reapproval is an immutable new plan decision within the same run. Its
// source attests the plan documents, and the run's original base stays fixed.
type Reapproval struct {
	ID                 string               `json:"id"`
	RunID              string               `json:"run_id"`
	EpicID             string               `json:"epic_id"`
	PreviousApprovalID string               `json:"previous_approval_id"`
	Source             policy.Source        `json:"source"`
	Plan               epicplan.Binding     `json:"plan"`
	Cancelled          []string             `json:"cancelled"`
	ProtectedPaths     []string             `json:"protected_paths"`
	CI                 []github.WorkflowRun `json:"ci"`
	InstallIndependent bool                 `json:"install_independent"`
	Confirmations      []TaskConfirmation   `json:"confirmations"`
	Actor              string               `json:"actor"`
	Reason             string               `json:"reason"`
	At                 string               `json:"at"`
}

type TaskConfirmation struct {
	TaskID       string                 `json:"task_id"`
	Counts       bool                   `json:"counts"`
	BriefVersion string                 `json:"brief_version"`
	Brief        epicplan.ApprovedBrief `json:"brief"`
}

type TaskBriefChoices struct {
	TaskID   string
	State    string
	Previous *epicplan.ApprovedBrief
	Current  epicplan.ApprovedBrief
}

// Permission contains the currently approved plan and the exact approval
// identity. The embedded record retains the run's starting identity and
// observation. Its Plan, Cancelled and ProtectedPaths fields describe the
// effective approval, whose attribution is in the record named by ApprovalID.
type Permission struct {
	Record
	ApprovalID string `json:"approval_id"`
}

func Approved(run Record, history []Reapproval) Permission {
	p := Permission{Record: run, ApprovalID: run.ID}
	if len(history) != 0 {
		a := history[len(history)-1]
		p.ApprovalID, p.Plan, p.Cancelled, p.ProtectedPaths = a.ID, a.Plan, a.Cancelled, a.ProtectedPaths
	}
	return p
}

func ReadReapprovals(q epicplan.Queryer, run string) ([]Reapproval, error) {
	rows, err := q.Query(`SELECT a.id,r.epic_id,a.record_json FROM epic_run_reapprovals a JOIN epic_runs r ON r.id=a.epic_run_id WHERE a.epic_run_id=? ORDER BY a.rowid`, run)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var history []Reapproval
	previous := run
	for rows.Next() {
		var id, epic, raw string
		var a Reapproval
		if err := rows.Scan(&id, &epic, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return nil, fmt.Errorf("read epic re-approval: %w", err)
		}
		if a.ID != id || a.EpicID != epic || a.RunID != run || a.PreviousApprovalID != previous || a.Plan.Snapshot == nil || a.Plan.Snapshot.Documents == nil || a.Confirmations == nil {
			return nil, fmt.Errorf("invalid recorded re-approval %s", id)
		}
		for _, c := range a.Confirmations {
			if !c.Counts || !c.Brief.Valid() || c.BriefVersion != "previous" && c.BriefVersion != "current" {
				return nil, fmt.Errorf("invalid recorded re-approval confirmation for %s", c.TaskID)
			}
		}
		history = append(history, a)
		previous = id
	}
	return history, rows.Err()
}

// PlanChanges compares the approved requirements, including cancellation and
// validation generation, with the proposed plan.
func PlanChanges(prior Permission, binding epicplan.Binding, cancelled, protected []string) []string {
	changes := epicplan.SnapshotChanges(*prior.Plan.Snapshot, *binding.Snapshot)
	if prior.Plan.Generation != binding.Generation && slices.Equal(prior.Plan.Snapshot.Validations, binding.Snapshot.Validations) {
		changes = append(changes, "validation list changed")
	}
	for _, id := range cancelled {
		if !slices.Contains(prior.Cancelled, id) {
			changes = append(changes, id+" cancelled")
		}
	}
	for _, id := range prior.Cancelled {
		if !slices.Contains(cancelled, id) {
			changes = append(changes, id+" no longer cancelled")
		}
	}
	if !slices.Equal(prior.ProtectedPaths, protected) {
		changes = append(changes, "protected paths changed")
	}
	return changes
}

func ValidateContinuation(q epicplan.Queryer, prior Permission, plan epicplan.Plan, cancelled []string) error {
	if prior.Plan.Snapshot == nil || prior.Plan.Snapshot.Documents == nil {
		return fmt.Errorf("pre-approval record has no full plan binding")
	}
	for _, task := range prior.Plan.Snapshot.Tasks {
		if plan.Binding.Snapshot.Task(task.ID) == nil || !slices.Contains(prior.Cancelled, task.ID) && slices.Contains(cancelled, task.ID) {
			return fmt.Errorf("re-approval cannot remove %s from the run; send the epic back for a fix, or refuse it", task.ID)
		}
	}
	// A task moved into the epic may still have a merge pending in an
	// earlier run. Only this run's attempts belong to its renewed plan.
	attempt, err := epicrecord.UnreconciledMergeAttempt(q, "", prior.EpicID, prior.ID)
	if err != nil {
		return err
	}
	if attempt != "" {
		return fmt.Errorf("reconcile prior epic merge attempt %s before re-approving the run", attempt)
	}
	return nil
}

func briefInPlan(task, approvalID string, binding epicplan.Binding) epicplan.ApprovedBrief {
	docs := binding.Snapshot.Documents
	brief := epicplan.ApprovedBrief{ApprovalID: approvalID, Commit: docs.Commit}
	for _, doc := range docs.Files {
		if doc.Subject == task {
			brief.Path, brief.Digest, brief.Missing = doc.Path, doc.Digest, doc.Missing
			break
		}
	}
	return brief
}

// ConfirmedBrief retains the last explicit choice even when its document
// predates the preceding plan.
func ConfirmedBrief(history []Reapproval, task string) *epicplan.ApprovedBrief {
	for i := len(history) - 1; i >= 0; i-- {
		for _, c := range history[i].Confirmations {
			if c.TaskID == task {
				return &c.Brief
			}
		}
	}
	return nil
}

// GoverningBrief supplies the latest explicit brief choice to the existing
// builder input while a rehearsal run is open. The first start receipt
// remains historical evidence and is still used outside this permission.
func GoverningBrief(q epicplan.Queryer, epic, task string) (*epicplan.ApprovedBrief, error) {
	if !enabled {
		return nil, nil
	}
	run, err := Open(q)
	if err != nil || run == nil || run.EpicID != epic {
		return nil, err
	}
	history, err := ReadReapprovals(q, run.ID)
	if err != nil {
		return nil, err
	}
	return ConfirmedBrief(history, task), nil
}

func BriefChoices(q epicplan.Queryer, prior Permission, history []Reapproval, plan epicplan.Plan, approvalID string) ([]TaskBriefChoices, error) {
	choices := []TaskBriefChoices{}
	for _, task := range plan.Tasks {
		var category string
		if err := q.QueryRow(`SELECT s.category FROM issues i JOIN workflow_states s ON s.workflow_id=i.workflow_id AND s.state=i.status WHERE i.id=?`, task.ID).Scan(&category); err != nil {
			return nil, err
		}
		if category == "unstarted" || category == "cancelled" {
			continue
		}
		old := ConfirmedBrief(history, task.ID)
		if old == nil {
			var err error
			old, err = epicplan.StartedBrief(q, task.ID)
			if err != nil {
				return nil, err
			}
		}
		if old == nil && prior.Plan.Snapshot.Task(task.ID) != nil {
			brief := briefInPlan(task.ID, prior.ApprovalID, prior.Plan)
			old = &brief
		}
		choices = append(choices, TaskBriefChoices{TaskID: task.ID, State: task.State, Previous: old, Current: briefInPlan(task.ID, approvalID, plan.Binding)})
	}
	return choices, nil
}

func (c TaskBriefChoices) Confirm(version string) (TaskConfirmation, error) {
	brief := c.Current
	switch version {
	case "previous":
		if c.Previous == nil || c.Previous.Missing {
			return TaskConfirmation{}, fmt.Errorf("no available previous brief for %s", c.TaskID)
		}
		brief = *c.Previous
	case "current":
	default:
		return TaskConfirmation{}, fmt.Errorf("choose previous or current brief for %s", c.TaskID)
	}
	return TaskConfirmation{TaskID: c.TaskID, Counts: true, BriefVersion: version, Brief: brief}, nil
}

// AdmitReapproval runs during append and replay. All confirmation choices must
// be accounted for, in plan order, against the preceding and proposed plans.
func AdmitReapproval(q epicplan.Queryer, a Reapproval) error {
	run, err := Open(q)
	if err != nil {
		return err
	}
	if run == nil || run.ID != a.RunID || run.EpicID != a.EpicID {
		return fmt.Errorf("re-approval requires the open epic run")
	}
	history, err := ReadReapprovals(q, run.ID)
	if err != nil {
		return err
	}
	prior := Approved(*run, history)
	if a.ID == "" || a.ID == run.ID || a.PreviousApprovalID != prior.ApprovalID || !a.InstallIndependent || !policy.Allows(a.Actor, policy.PersonDecisions) || strings.TrimSpace(a.Reason) == "" || a.Source.Ref != run.Base.Ref {
		return fmt.Errorf("invalid epic re-approval identity or confirmation")
	}
	if err := ProtectedPaths(a.ProtectedPaths); err != nil {
		return err
	}
	repo, err := github.ParseOrigin("https://github.com/" + run.Repository)
	if err != nil {
		return err
	}
	if err := github.ValidateGreenCI(repo, strings.TrimPrefix(a.Source.Ref, "origin/"), a.Source.Commit, a.CI); err != nil {
		return err
	}
	plan, err := epicplan.Preview(q, a.EpicID)
	if err != nil {
		return err
	}
	if err := validateApprovedPlan(q, plan, a.Plan, a.Cancelled, a.Source.Commit); err != nil {
		return err
	}
	plan.Binding = a.Plan
	if err := ValidateContinuation(q, prior, plan, a.Cancelled); err != nil {
		return err
	}
	if len(PlanChanges(prior, a.Plan, a.Cancelled, a.ProtectedPaths)) == 0 {
		return fmt.Errorf("re-approval requires a changed plan")
	}
	return admitTaskConfirmations(q, prior, history, plan, a)
}

func admitTaskConfirmations(q epicplan.Queryer, prior Permission, history []Reapproval, plan epicplan.Plan, a Reapproval) error {
	choices, err := BriefChoices(q, prior, history, plan, a.ID)
	if err != nil {
		return err
	}
	if a.Confirmations == nil || len(choices) != len(a.Confirmations) {
		return fmt.Errorf("re-approval requires confirmation for every started or built task")
	}
	for i, choice := range choices {
		expected, err := choice.Confirm(a.Confirmations[i].BriefVersion)
		if err != nil {
			return err
		}
		if expected != a.Confirmations[i] {
			return fmt.Errorf("re-approval confirmation differs from the approved brief choices for %s", choice.TaskID)
		}
	}
	return nil
}
