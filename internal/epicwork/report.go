package epicwork

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
)

// Report is an ordered page of observations. Rows are attributed to a task
// when applicable. It contains no readiness decision or authorization.
type Report struct {
	EpicID   string          `json:"epic_id"`
	Title    string          `json:"title"`
	Sections []ReportSection `json:"sections"`
}

type ReportSection struct {
	Heading string       `json:"heading"`
	Facts   []ReportFact `json:"facts"`
}

type ReportFact struct {
	TaskID string `json:"task_id,omitempty"`
	Text   string `json:"text"`
	// Literals preserve structured paths when wrapping the human output.
	Literals []string `json:"-"`
}

const (
	reportRules = iota
	reportWaivers
	reportFindings
	reportChecks
	reportCI
	reportReviews
	reportConflicts
	reportQuestions
	reportPlanChanges
	reportValidations
)

func newReport(id string) Report {
	r := Report{EpicID: id}
	for _, heading := range []string{
		"RULES CHANGED", "WAIVERS", "OPEN FINDINGS", "CHECKS BY COMMIT", "CI BY COMMIT",
		"REVIEWS", "CONFLICTS", "QUESTIONS", "PLAN CHANGES", "VALIDATIONS",
	} {
		r.Sections = append(r.Sections, ReportSection{Heading: heading, Facts: []ReportFact{}})
	}
	return r
}

func (r *Report) add(section int, task, format string, args ...any) *ReportFact {
	s := &r.Sections[section]
	s.Facts = append(s.Facts, ReportFact{TaskID: task, Text: fmt.Sprintf(format, args...)})
	return &s.Facts[len(s.Facts)-1]
}

type reportReader struct {
	root         string
	conn         *sql.Tx
	current      *policy.Effective
	policyCommit string
	landingRun   *epicrun.View
	landing      *epicrecord.LandingBinding
	fixedReviews map[string]string
	Report
}

// ReadReport uses one read-only projection snapshot. Gathering the report
// never appends an event, runs a check or changes the installed projection
// or Git state.
func ReadReport(o Options) (Report, error) {
	conn, cleanup, err := journal.OpenReadOnlyProjection(o.WorkspaceRoot, o.MigrationsFS)
	if err != nil {
		return Report{}, err
	}
	defer cleanup()
	tx, err := conn.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Report{}, fmt.Errorf("begin epic report snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	r := reportReader{root: o.WorkspaceRoot, conn: tx, Report: newReport(o.EpicID)}
	if err := r.read(); err != nil {
		return Report{}, fmt.Errorf("epic report: %w", err)
	}
	return r.Report, nil
}

func (r *reportReader) read() error {
	var kind string
	err := r.conn.QueryRow(`SELECT kind,title FROM issues WHERE id=?`, r.EpicID).Scan(&kind, &r.Title)
	if errors.Is(err, sql.ErrNoRows) {
		return &issues.NotFoundError{IssueID: r.EpicID}
	}
	if err != nil {
		return err
	}
	if kind != "epic" {
		return fmt.Errorf("issue %s is a %s; report requires an epic", r.EpicID, kind)
	}
	// Enumerate tasks and the validation generation from the projection. Read
	// live document currency in readPlan, where unavailable evidence is shown
	// as a stale approval without preventing the report.
	plan, err := epicplan.PreviewWithSummaries(r.conn, r.EpicID)
	if err != nil {
		return err
	}
	loaded, err := policy.Load(r.root)
	if err != nil {
		r.add(reportRules, "", "default-branch policy missing: %s", err)
	} else {
		r.current, r.policyCommit = &loaded.Effective, loaded.Source.Commit
		r.add(reportRules, "", "Policy %s", strings.TrimSpace(loaded.Source.Ref+" "+loaded.Source.Commit))
	}
	tasks := 0
	for _, task := range plan.Tasks {
		if task.Kind == "task" {
			tasks++
			if err := r.readTask(task); err != nil {
				return fmt.Errorf("task %s: %w", task.ID, err)
			}
		}
	}
	if tasks == 0 {
		r.add(reportRules, "", "No tasks recorded")
	}
	if err := r.readPlan(plan.Binding); err != nil {
		return err
	}
	if r.landing != nil {
		b, err := epiclanding.Binding(r.conn, r.root, epicrun.Approved(r.landingRun.Run, r.landingRun.Reapprovals))
		if err != nil || b != *r.landing {
			return fmt.Errorf("landing binding changed while reading decision page")
		}
	}
	for i := range r.Sections {
		if len(r.Sections[i].Facts) == 0 {
			r.add(i, "", "No task records in this epic")
		}
	}
	return nil
}

func (r *reportReader) readPlan(binding epicplan.Binding) error {
	if err := r.readPreApproval(); err != nil {
		return err
	}
	runID, hasApproval, err := r.readPlanConfirmation(binding)
	if err != nil {
		return err
	}
	history, err := r.readValidationChanges(hasApproval, runID)
	if err != nil {
		return err
	}
	views, err := epicplan.Views(r.conn, r.EpicID, r.root)
	if err != nil {
		return err
	}
	if r.landingRun != nil && r.landingRun.State != "withdrawn" {
		var effective policy.Effective
		if r.current != nil {
			effective = *r.current
		}
		if err := epiclanding.ApplyValidationCurrency(views, r.landing, effective, r.root); err != nil {
			return err
		}
	}
	if err := r.readEpicChecks(views); err != nil {
		return err
	}
	if len(views) == 0 {
		if history {
			r.add(reportValidations, "", "No active validations (validation history recorded under PLAN CHANGES)")
		} else {
			r.add(reportValidations, "", "No validations recorded")
		}
	}
	for _, v := range views {
		text := fmt.Sprintf("%s · %s · %s · %s", v.ID, v.State, v.Claim, v.Verifier)
		if v.Recipe != "" {
			text += " · " + v.Recipe
		}
		if v.AfterLanding != "" {
			text += " · " + v.Timing()
		}
		if v.Pass != nil {
			if v.Pass.Generation != v.Generation {
				text += fmt.Sprintf(" · evidence from previous revision %d", v.Pass.Generation)
			}
			text += fmt.Sprintf(" · %s at %s · %s · %s", v.Pass.Outcome, v.Pass.Commit, v.Pass.Actor, v.Pass.ID)
		}
		r.add(reportValidations, "", "%s", text).Literals = []string{v.Recipe}
	}
	return nil
}

// Find the first approval whose validation-list generation includes each
// revision, within that revision's lifetime. An edit superseded before an
// approval was never itself part of an approved list.
func (r *reportReader) readValidationChanges(hasApproval bool, runID string) (bool, error) {
	if runID != "" {
		r.add(reportPlanChanges, "", "Validation revision history for pre-approved run %s", runID)
	}
	rows, err := r.conn.Query(`WITH revisions AS (
 SELECT ordinal,generation,claim,verifier,recipe,after_landing,removed,
 lead(generation) OVER (PARTITION BY ordinal ORDER BY generation) AS next_generation
 FROM epic_validation_changes WHERE epic_id=?
), approvals AS (
 SELECT id,actor,json_extract(binding_json,'$.generation') AS generation, 0 AS phase, rowid
 FROM person_decisions WHERE kind='approve-epic' AND subject_id=? AND ?=''
 UNION ALL
 SELECT id,json_extract(record_json,'$.actor'),json_extract(record_json,'$.plan.generation'),0,rowid
 FROM epic_runs WHERE id=?
 UNION ALL
 SELECT a.id,json_extract(a.record_json,'$.actor'),json_extract(a.record_json,'$.plan.generation'),1,a.rowid
 FROM epic_run_reapprovals a WHERE a.epic_run_id=?
)
SELECT r.ordinal,r.generation,r.claim,r.verifier,r.recipe,r.after_landing,r.removed,r.next_generation IS NOT NULL,
 (SELECT a.id || ' · ' || a.actor FROM approvals a WHERE a.generation>=r.generation
 AND (r.next_generation IS NULL OR a.generation<r.next_generation) ORDER BY a.phase, a.rowid LIMIT 1)
FROM revisions r ORDER BY r.generation`, r.EpicID, r.EpicID, runID, runID, runID)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	seen := map[int]bool{}
	for rows.Next() {
		var ordinal, revision int
		var claim, verifier, recipe, afterLanding string
		var removed, superseded bool
		var confirmedBy sql.NullString
		if err := rows.Scan(&ordinal, &revision, &claim, &verifier, &recipe, &afterLanding, &removed, &superseded, &confirmedBy); err != nil {
			return false, err
		}
		action := "added"
		switch {
		case removed:
			action = "removed"
		case seen[ordinal]:
			action = "changed"
		}
		seen[ordinal] = true
		state := "awaiting first approval"
		switch {
		case confirmedBy.Valid:
			state = "confirmed by approval " + confirmedBy.String
		case superseded:
			state = "superseded before approval"
		case hasApproval:
			action += " since approval"
			state = "awaiting approval"
		}
		text := fmt.Sprintf("V%d · %s · revision %d · %s · %s", ordinal, action, revision, claim, verifier)
		if recipe != "" {
			text += " · " + recipe
		}
		if afterLanding != "" {
			text += " · " + (epicplan.Validation{AfterLanding: afterLanding}).Timing()
		}
		r.add(reportPlanChanges, "", "%s · %s", text, state).Literals = []string{recipe}
	}
	return len(seen) > 0, rows.Err()
}
