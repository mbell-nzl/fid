// Package status assembles fid status: what needs a person, the work in
// progress and to do, policy health, and how current the ledger's backup is.
// Text and JSON are both rendered from one Result.
package status

import (
	"fmt"
	"io/fs"
	"time"

	"github.com/mbell-nzl/fid/internal/backup"
	"github.com/mbell-nzl/fid/internal/checkrun/checkslots"
	"github.com/mbell-nzl/fid/internal/decisionview"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/next"
	"github.com/mbell-nzl/fid/internal/questions"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// NeedsYouBackup is the kind of item that says the backup needs a person.
// Later tasks add kinds for epic plans and untriaged work.
const NeedsYouBackup = "backup"

// CreateTaskCommand is the command the empty project's hint names.
const CreateTaskCommand = "fid issue create --kind task --title <title> --actor human:<name> --idempotency-key <key>"

type Options struct {
	WorkspaceRoot string
	MigrationsFS  fs.FS
	// Environment locates user config, as fid backup's does.
	Environment []string
	// Now is when status is judged, in the time zone it shows times in.
	Now time.Time
	// Since changes only the merge window; nil means the last 24 hours.
	Since *string
}

// Result is everything fid status shows, uncapped.
type Result struct {
	EpicRun       *OpenEpicRun
	EpicUpdates   []epicmerge.Receipt
	CICandidates  []CICandidate
	WaitingChecks []checkslots.Waiting
	GeneratedAt   time.Time
	MergedSince   time.Time
	Merged        []MergedTask
	mergedWindow  string
	Backup        Backup
	NeedsYou      []NeedsYouItem
	Warnings      []Warning
	InProgress    issues.OverviewSection
	Ready         issues.OverviewSection
	Next          *string
	entries       map[string]next.Entry
	answers       map[string]*questions.Answer
	lanes         map[string]*string
	blockers      map[string][]string
	merges        map[string]*mergerecord.ReviewState
	epicMerges    map[string]*epicmerge.Receipt
	approvals     map[string]decisionview.Approval
	judges        map[string][]reviewrecord.RoundView
	// titles includes subjects hidden from the board, from the same snapshot.
	// It is presentation data only; Fields keeps the existing JSON contract.
	titles map[string]string
	// Hint is set only when the project has no epics or tasks at all.
	Hint *Hint
}

// NeedsYouItem is something waiting on a person, with what to do next.
// Subject names the issue it's about, when it is about one.
type NeedsYouItem struct {
	Kind       string   `json:"kind"`
	Summary    string   `json:"summary"`
	NextAction *string  `json:"next_action"`
	Subject    *Subject `json:"subject"`
}

type Subject struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type Hint struct {
	Summary    string `json:"summary"`
	NextAction string `json:"next_action"`
}

// Build reads the project's work and its backup health.
func Build(options Options) (Result, error) {
	return build(options, nil)
}

func build(options Options, afterOverview func()) (Result, error) {
	overview, planned, result, err := readWork(options, afterOverview)
	if err != nil {
		return Result{}, fmt.Errorf("read status: %w", err)
	}
	health, err := backup.ReadHealth(backup.HealthOptions{WorkspaceRoot: options.WorkspaceRoot, Environment: options.Environment, Now: options.Now})
	if err != nil {
		return Result{}, fmt.Errorf("read status: %w", err)
	}
	result.WaitingChecks, err = checkslots.Read(options.WorkspaceRoot)
	if err != nil {
		return Result{}, fmt.Errorf("read waiting checks: %w", err)
	}
	result.GeneratedAt, result.Backup = options.Now, describeBackup(health, options.Now)
	result.InProgress, result.entries = overview.InProgress, map[string]next.Entry{}
	result.lanes = planned.Lanes
	result.blockers = planned.Blockers
	for _, entry := range planned.Queue {
		result.entries[entry.ID] = entry
	}
	result.Ready = result.readySection(overview.ToDo)
	if planned.Kind == next.KindNew && planned.Task != nil {
		result.Next = &planned.Task.ID
	}
	result.addWaiting(planned)
	result.addClosableEpics(overview)
	result.checkWorktrees(options.WorkspaceRoot, planned)
	if health.State == backup.HealthNeedsYou {
		result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: NeedsYouBackup, Summary: result.Backup.Summary, NextAction: result.Backup.NextAction})
	}
	if overview.Empty {
		result.Hint = &Hint{Summary: "No tasks yet", NextAction: CreateTaskCommand}
	}
	return *result, nil
}

// Fields is the result as the project.status JSON result.
func (result Result) Fields() map[string]any {
	fields := map[string]any{
		"generated_at": result.GeneratedAt.UTC().Format(time.RFC3339),
		"backup":       result.Backup,
		"needs_you":    result.needsYouFields(),
		"warnings":     result.Warnings,
		"in_progress": mapSection(result.InProgress, func(task issues.OverviewTask) workingTask {
			task.Lane = result.lanes[task.ID]
			if blockers, ok := result.blockers[task.ID]; ok {
				task.BlockedBy = blockers
			}
			return workingTask{OverviewTask: task, Answer: result.answers[task.ID], Working: result.entries[task.ID].Working, Kept: result.entries[task.ID].Kept, Merge: result.merges[task.ID], EpicMerge: result.epicMerges[task.ID], Approval: result.approvals[task.ID], JudgeRounds: result.judges[task.ID]}
		}),
		"ready": result.readyFields(),
		"hint":  result.Hint,
	}
	if result.EpicRun != nil {
		fields["epic_run"] = result.EpicRun
	}
	if len(result.EpicUpdates) != 0 {
		fields["epic_updates"] = result.EpicUpdates
	}
	if len(result.CICandidates) > 0 {
		fields["ci_candidates"] = result.CICandidates
	}
	if len(result.WaitingChecks) > 0 {
		fields["waiting_checks"] = result.WaitingChecks
	}
	if !result.MergedSince.IsZero() {
		fields["merged_since"] = result.MergedSince.UTC().Format(time.RFC3339)
		fields["merged"] = result.Merged
	}
	return fields
}

func (result Result) needsYouFields() []any {
	items := make([]any, 0, len(result.NeedsYou))
	for _, item := range result.NeedsYou {
		if item.Subject != nil {
			if lane, task := result.lanes[item.Subject.ID]; task {
				items = append(items, struct {
					NeedsYouItem
					Lane *string `json:"lane"`
				}{NeedsYouItem: item, Lane: lane})
				continue
			}
		}
		items = append(items, item)
	}
	return items
}
