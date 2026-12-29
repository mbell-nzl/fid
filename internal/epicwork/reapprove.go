package epicwork

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
)

// TaskAnswer is the person's choice at the terminal. The binding itself is
// derived from the exact preview and checked again at journal admission.
type TaskAnswer struct {
	TaskID       string
	Counts       bool
	BriefVersion string
}

func prepareReapproval(q epicplan.Queryer, root string, history []epicrun.Reapproval, preview *PreApprovalPreview) error {
	prior := *preview.Prior
	if prior.Repository != preview.Repository || prior.Base.Ref != preview.Base.Ref {
		return fmt.Errorf("the run's repository or default branch changed; send the epic back for a fix, or refuse it")
	}
	preview.Plan.Changes = epicrun.PlanChanges(prior, preview.Plan.Binding, epicrun.CancelledTasks(preview.Plan), preview.ProtectedPaths)
	if len(preview.Plan.Changes) == 0 {
		return fmt.Errorf("open epic run already exists for %s and its plan is current", prior.EpicID)
	}
	var err error
	preview.Choices, err = epicrun.BriefChoices(q, prior, history, preview.Plan, "")
	if err != nil {
		return err
	}
	preview.Delta, err = reapprovalDelta(root, prior, *preview)
	return err
}

func reapprovalEffect(q *sql.DB, o PreApprovalOptions, p PreApprovalPreview, ci []github.WorkflowRun, answers []TaskAnswer, at time.Time) (journal.Effect, RunResult, error) {
	id, err := journal.GenerateID("ERA", func(id string) (bool, error) {
		var count int
		err := q.QueryRow(`SELECT count(*) FROM epic_run_reapprovals WHERE id=?`, id).Scan(&count)
		return count > 0, err
	})
	if err != nil {
		return journal.Effect{}, RunResult{}, err
	}
	confirmed, err := confirmTaskAnswers(o.WorkspaceRoot, id, p.Choices, answers)
	if err != nil {
		return journal.Effect{}, RunResult{}, err
	}
	run, err := epicrun.Open(q)
	if err != nil {
		return journal.Effect{}, RunResult{}, err
	}
	if run == nil {
		return journal.Effect{}, RunResult{}, fmt.Errorf("epic run changed after preview")
	}
	a := epicrun.Reapproval{ID: id, RunID: run.ID, EpicID: run.EpicID, PreviousApprovalID: p.Prior.ApprovalID,
		Source: p.Base, Plan: p.Plan.Binding, Cancelled: epicrun.CancelledTasks(p.Plan), ProtectedPaths: p.ProtectedPaths,
		CI: ci, InstallIndependent: true, Confirmations: confirmed, Actor: o.Actor, Reason: o.Reason, At: at.Format(time.RFC3339)}
	effect := journal.Effect{Op: "insert", Table: "epic_run_reapprovals", PK: map[string]any{"id": id}, Values: map[string]any{"epic_run_id": run.ID, "record_json": encode(a)}}
	return effect, RunResult{Run: *run, Reapproval: &a}, nil
}

func confirmTaskAnswers(root, approvalID string, choices []epicrun.TaskBriefChoices, answers []TaskAnswer) ([]epicrun.TaskConfirmation, error) {
	if len(choices) != len(answers) {
		return nil, fmt.Errorf("re-approval requires confirmation for every started or built task")
	}
	confirmed := []epicrun.TaskConfirmation{}
	for i, choice := range choices {
		if answers[i].TaskID != choice.TaskID || !answers[i].Counts {
			return nil, fmt.Errorf("re-approval requires %s to still count; send the epic back for a fix, or refuse it", choice.TaskID)
		}
		choice.Current.ApprovalID = approvalID
		c, err := choice.Confirm(answers[i].BriefVersion)
		if err != nil {
			return nil, err
		}
		if c.Brief.Path != "" {
			if _, err := readablePlanDocument(root, c.Brief.Commit, c.Brief.Path, c.Brief.Digest); err != nil {
				return nil, err
			}
		}
		confirmed = append(confirmed, c)
	}
	return confirmed, nil
}
