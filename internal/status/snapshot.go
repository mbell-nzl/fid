package status

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/decisionview"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/next"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/questions"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// readWork keeps status's grouping and next's queue on one projection snapshot.
// afterOverview lets tests commit a concurrent transition between the reads.
func readWork(options Options, afterOverview func()) (issues.Overview, next.Result, *Result, error) {
	if _, err := journal.EnsureProjectionFresh(options.WorkspaceRoot, options.MigrationsFS); err != nil {
		return issues.Overview{}, next.Result{}, nil, err
	}
	conn, err := fiddb.Open(filepath.Join(config.LedgerDir(options.WorkspaceRoot), config.DatabaseFileName))
	if err != nil {
		return issues.Overview{}, next.Result{}, nil, err
	}
	defer func() { _ = conn.Close() }()
	tx, err := conn.Begin()
	if err != nil {
		return issues.Overview{}, next.Result{}, nil, fmt.Errorf("begin status snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	overview, err := issues.ReadOverviewFrom(tx)
	if err != nil {
		return issues.Overview{}, next.Result{}, nil, err
	}
	if afterOverview != nil {
		afterOverview()
	}
	planned, err := next.ReadFrom(tx, next.Options{WorkspaceRoot: options.WorkspaceRoot, Clock: func() time.Time { return options.Now }})

	if err != nil {
		return issues.Overview{}, next.Result{}, nil, err
	}
	result := &Result{NeedsYou: []NeedsYouItem{}, Warnings: []Warning{}, merges: map[string]*mergerecord.ReviewState{}, approvals: map[string]decisionview.Approval{}, judges: map[string][]reviewrecord.RoundView{}}
	result.answers = map[string]*questions.Answer{}
	result.epicMerges = map[string]*epicmerge.Receipt{}
	for task, question := range planned.LatestQuestions {
		result.answers[task] = question.Answer
	}
	if err := result.addAutomaticStop(tx); err != nil {
		return issues.Overview{}, next.Result{}, nil, err
	}
	if err := result.readTitles(tx); err != nil {
		return issues.Overview{}, next.Result{}, nil, err
	}
	result.EpicUpdates, err = epicmerge.CleanUpdates(tx)
	if err != nil {
		return issues.Overview{}, next.Result{}, nil, err
	}
	run, err := result.addOpenEpicRun(tx, options.WorkspaceRoot)
	if err != nil {
		return issues.Overview{}, next.Result{}, nil, err
	}
	if err := result.addEpicPlans(tx, options.WorkspaceRoot, run); err != nil {
		return issues.Overview{}, next.Result{}, nil, err
	}
	if err := result.addUnaccepted(tx, options.WorkspaceRoot, run); err != nil {
		return issues.Overview{}, next.Result{}, nil, err
	}
	for _, group := range [][]issues.OverviewTask{overview.InProgress.Tasks, overview.ToDo.Tasks} {
		for i := range group {
			repair, err := epicrun.ReadRepair(tx, group[i].ID)
			if err != nil {
				return issues.Overview{}, next.Result{}, nil, err
			}
			if repair != nil {
				group[i].EpicID = &repair.EpicID
			}
		}
	}
	tasks := append([]issues.OverviewTask{}, overview.InProgress.Tasks...)
	for _, epic := range overview.InProgress.Epics {
		tasks = append(tasks, epic.Tasks...)
	}
	loaded, policyErr := policy.Load(options.WorkspaceRoot)
	for _, task := range tasks {
		receipt, err := epicmerge.TaskReceipt(tx, task.ID)
		if err != nil {
			return issues.Overview{}, next.Result{}, nil, err
		}
		if receipt != nil && task.Status != "in_epic" {
			run, err := epicrun.ForTask(tx, task.ID)
			if err != nil {
				return issues.Overview{}, next.Result{}, nil, err
			}
			if run == nil || !run.Target().Equal(&receipt.Attempt.Permit.Request.Target) {
				receipt = nil
			}
		}
		if receipt != nil {
			result.epicMerges[task.ID] = receipt
		}
		result.judges[task.ID], err = reviewrecord.JudgeViews(options.WorkspaceRoot, tx, task.ID)
		if err != nil {
			return issues.Overview{}, next.Result{}, nil, err
		}
		state, err := mergerecord.ReadReviewState(tx, task.ID)
		if err != nil {
			return issues.Overview{}, next.Result{}, nil, err
		}
		if state != nil {
			result.merges[task.ID] = state
		}
		observation := planned.Observations[task.ID]
		if err := result.readApproval(options.WorkspaceRoot, tx, task.ID, observation); err != nil {
			return issues.Overview{}, next.Result{}, nil, err
		}
		if task.Status == "in_review" && receipt == nil {
			if policyErr == nil && state == nil && observation.Snapshot.Handoff != nil && len(loaded.Effective.RequiredGitHubChecks) != 0 {
				h := observation.Snapshot.Handoff
				result.CICandidates = append(result.CICandidates, CICandidate{
					TaskID: task.ID, EpicID: task.EpicID, HandoffID: h.ID, Head: h.Head, PR: h.PR,
					RequiredChecks: loaded.Effective.RequiredGitHubChecks,
				})
			}
			if err := result.addReviewAction(options.WorkspaceRoot, tx, task.ID, observation); err != nil {
				return issues.Overview{}, next.Result{}, nil, err
			}
		}
		if err := result.addReworkLimit(tx, task.ID, observation.ReworkLimit); err != nil {
			return issues.Overview{}, next.Result{}, nil, err
		}
	}
	if err := result.readPendingPosts(tx); err != nil {
		return issues.Overview{}, next.Result{}, nil, err
	}
	if err := result.readMerged(tx, options); err != nil {
		return issues.Overview{}, next.Result{}, nil, err
	}
	// CI candidates and policy warnings share the same trusted policy read.
	result.Warnings = append(policyWarnings(loaded, policyErr), result.Warnings...)
	return overview, planned, result, nil
}

func (result *Result) readTitles(conn fiddb.Queryer) error {
	rows, err := conn.Query(`SELECT id, title FROM issues`)
	if err != nil {
		return fmt.Errorf("read status titles: %w", err)
	}
	defer func() { _ = rows.Close() }()
	result.titles = map[string]string{}
	for rows.Next() {
		var id, title string
		if err := rows.Scan(&id, &title); err != nil {
			return fmt.Errorf("read status title: %w", err)
		}
		result.titles[id] = title
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read status titles: %w", err)
	}
	return nil
}
