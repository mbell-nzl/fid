// Package show assembles fid show: one issue with its epic and task, what
// blocks it and what it blocks, its criteria and its children. Text and
// JSON are both rendered from one Result.
package show

import (
	"fmt"
	"io/fs"
	"time"

	"github.com/mbell-nzl/fid/internal/decisionview"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/mergeready"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	"github.com/mbell-nzl/fid/internal/status"
)

type Options struct {
	WorkspaceRoot string
	MigrationsFS  fs.FS
	ID            string
	Now           time.Time
}

// Result is everything fid show shows. Later tasks add reviews, what needs a
// person, and what's next.
type Result struct {
	issues.IssueView
	Working        *holds.Working
	Kept           *holds.Kept
	Now            time.Time
	Checks         []Check
	Floor          *policy.Floor
	ChecksBase     *string
	Warnings       []status.Warning
	Approval       decisionview.Approval
	Completion     *Completion
	JudgeRounds    []reviewrecord.RoundView
	EpicPlan       *EpicPlan
	ApprovedBrief  *epicplan.ApprovedBrief
	Usage          *Usage
	Moves          []Move
	MergeReadiness *mergeready.Result
}

// Build reads the issue whose ID is exactly options.ID.
func Build(options Options) (Result, error) {
	view, err := issues.ReadIssueView(issues.GetOptions{WorkspaceRoot: options.WorkspaceRoot, MigrationsFS: options.MigrationsFS, ID: options.ID})
	if err != nil {
		return Result{}, fmt.Errorf("read show: %w", err)
	}
	result := Result{IssueView: view, Now: options.Now}
	if err := result.readMoves(options.WorkspaceRoot); err != nil {
		return Result{}, fmt.Errorf("read show moves: %w", err)
	}
	if err := result.readEpic(options.WorkspaceRoot); err != nil {
		return Result{}, fmt.Errorf("read epic plan: %w", err)
	}
	if err := result.readApprovedBrief(options.WorkspaceRoot); err != nil {
		return Result{}, fmt.Errorf("read approved brief: %w", err)
	}
	if err := result.readUsage(options.WorkspaceRoot); err != nil {
		return Result{}, fmt.Errorf("read show usage: %w", err)
	}
	if err := result.readCompletion(options.WorkspaceRoot); err != nil {
		return Result{}, fmt.Errorf("read show completion: %w", err)
	}
	if err := result.readJudges(options.WorkspaceRoot); err != nil {
		return Result{}, fmt.Errorf("read show judge: %w", err)
	}
	result.readChecks(options.WorkspaceRoot)
	if err := result.readApproval(options.WorkspaceRoot); err != nil {
		return Result{}, fmt.Errorf("read show approval: %w", err)
	}
	if err := result.readMergeReadiness(options.WorkspaceRoot); err != nil {
		return Result{}, fmt.Errorf("read show merge readiness: %w", err)
	}
	if hold := view.OpenHold; hold != nil && (hold.Kept || hold.Waiting() || !hold.Lapsed(options.Now) || view.Issue.StatusCategory == "started") {
		result.Working = holds.Describe(*hold, project.WorktreeID(options.WorkspaceRoot), options.Now)
		if hold.Kept || hold.Waiting() || view.Issue.StatusCategory == "started" {
			result.Kept = holds.DescribeKept(*hold, project.WorktreeID(options.WorkspaceRoot), options.Now)
		}
	}
	return result, nil
}

// Fields is the result as the issue.show JSON result. Its blocks links
// include those whose other end is completed or cancelled.
func (result Result) Fields() map[string]any {
	fields := map[string]any{
		"completion":            result.Completion,
		"approval":              result.Approval.Decision,
		"no_other_model_review": result.Approval.NoOtherModelReview,
		"floor":                 result.Floor,
		"handoff":               result.Handoff,
		"questions":             result.Questions,
		"checks":                result.Checks,
		"checks_base":           result.ChecksBase,
		"warnings":              result.Warnings,
		"issue":                 result.Issue,
		"state":                 result.State,
		"epic":                  result.Epic,
		"task":                  result.Task,
		"blocked_by":            result.BlockedBy,
		"blocks":                result.Blocks,
		"progress":              result.Progress,
		"children":              result.childrenFields(),
		"working":               result.Working,
		"kept":                  result.Kept,
		"scheduling":            result.Scheduling,
	}
	if result.Repair != nil {
		fields["epic_repair"] = result.Repair
	}
	if result.FixReview != nil {
		fields["epic_fix_review"] = result.FixReview
	}
	if result.EpicMerge != nil {
		fields["epic_merge"] = result.EpicMerge
	}
	if result.Target != nil {
		fields["target"] = result.Target
	}
	if len(result.Moves) > 0 {
		fields["moves"] = result.Moves
	}
	if result.MergeReadiness != nil {
		fields["merge_readiness"] = result.MergeReadiness
	}
	if result.ApprovedBrief != nil {
		fields["approved_brief"] = result.ApprovedBrief
	}
	if result.EpicPlan != nil {
		fields["epic_approval"] = result.EpicPlan.Approval
		if result.EpicPlan.PreApproval != nil {
			fields["pre_approval"] = result.EpicPlan.PreApproval
		}
		fields["plan"] = result.EpicPlan.Plan.Tasks
		fields["validations"] = result.EpicPlan.Validations
	}
	if len(result.JudgeRounds) > 0 {
		fields["judge_rounds"] = result.JudgeRounds
	}
	if result.Usage != nil {
		fields["usage"] = result.Usage
	}
	if result.Approval.Waivers != nil {
		fields["waivers"] = result.Approval.Waivers
	}
	if result.Approval.NoSeparateReview {
		fields["no_separate_review"] = true
	}
	if result.Merge != nil {
		fields["merge"] = result.Merge
	}
	return fields
}

// Only an epic's task entries have a lane, including null for an unset lane.
func (result Result) childrenFields() any {
	if result.Issue.Kind != "epic" {
		return result.Children
	}
	type taskChild struct {
		issues.ChildIssue
		Lane *string `json:"lane"`
	}
	children := make([]taskChild, 0, len(result.Children))
	for _, child := range result.Children {
		children = append(children, taskChild{ChildIssue: child, Lane: child.Lane})
	}
	return children
}

func (r *Result) readApprovedBrief(root string) error {
	if r.Issue.Kind != "task" {
		return nil
	}
	q, err := reviewwork.OpenProjection(root)
	if err != nil {
		return err
	}
	defer func() { _ = q.Close() }()
	if r.Issue.ParentID != nil {
		r.ApprovedBrief, err = epicrun.GoverningBrief(q, *r.Issue.ParentID, r.Issue.ID)
		if err != nil || r.ApprovedBrief != nil {
			return err
		}
	}
	r.ApprovedBrief, err = epicplan.StartedBrief(q, r.Issue.ID)
	return err
}
