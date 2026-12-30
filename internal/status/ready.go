package status

import (
	"path/filepath"

	"github.com/mbell-nzl/fid/internal/decisionview"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/next"
	"github.com/mbell-nzl/fid/internal/questions"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

type workingTask struct {
	JudgeRounds []reviewrecord.RoundView `json:"judge_rounds,omitempty"`
	issues.OverviewTask
	Answer    *questions.Answer        `json:"answer,omitempty"`
	Working   *holds.Working           `json:"working"`
	Kept      *holds.Kept              `json:"kept"`
	Merge     *mergerecord.ReviewState `json:"merge,omitempty"`
	EpicMerge *epicmerge.Receipt       `json:"epic_merge,omitempty"`
	decisionview.Approval
}

type section[T any] struct {
	Epics []epic[T] `json:"epics"`
	Tasks []T       `json:"tasks"`
}

type epic[T any] struct {
	issues.OverviewEpic
	Tasks []T `json:"tasks"`
}

// mapSection adds read-only details without changing status's grouping or order.
func mapSection[T any](source issues.OverviewSection, task func(issues.OverviewTask) T) section[T] {
	result := section[T]{Epics: []epic[T]{}, Tasks: []T{}}
	for _, item := range source.Epics {
		listed := epic[T]{OverviewEpic: item, Tasks: []T{}}
		for _, child := range item.Tasks {
			listed.Tasks = append(listed.Tasks, task(child))
		}
		result.Epics = append(result.Epics, listed)
	}
	for _, item := range source.Tasks {
		result.Tasks = append(result.Tasks, task(item))
	}
	return result
}

// readySection leaves tasks in blocked epics out of READY and its row cap.
// Use the epic blockers themselves: a hold or another reason can take
// precedence over epic-blocked in next's verdict.
func (result Result) readySection(source issues.OverviewSection) issues.OverviewSection {
	ready := issues.OverviewSection{Epics: []issues.OverviewEpic{}, Tasks: []issues.OverviewTask{}}
	filter := func(tasks []issues.OverviewTask) []issues.OverviewTask {
		listed := []issues.OverviewTask{}
		for _, task := range tasks {
			if len(result.entries[task.ID].EpicBlockedBy) == 0 {
				listed = append(listed, task)
			}
		}
		return listed
	}
	for _, epic := range source.Epics {
		tasks := filter(epic.Tasks)
		if len(epic.Tasks) > 0 && len(tasks) == 0 {
			continue
		}
		epic.Tasks = tasks
		ready.Epics = append(ready.Epics, epic)
	}
	ready.Tasks = filter(source.Tasks)
	return ready
}

func (result Result) readyFields() any {
	type readyTask struct {
		next.Entry
		Answer *questions.Answer `json:"answer,omitempty"`
	}
	listed := mapSection(result.Ready, func(task issues.OverviewTask) readyTask {
		return readyTask{Entry: result.entries[task.ID], Answer: result.answers[task.ID]}
	})
	return struct {
		Next *string `json:"next"`
		section[readyTask]
	}{Next: result.Next, section: listed}
}

// readyVerdict uses next's verdict, with status's two display differences:
// a task already held here is working here, and other eligible rows are blank.
func (result Result) readyVerdict(task issues.OverviewTask) (string, display.Role) {
	entry := result.entries[task.ID]
	if hold := entry.Working; hold != nil && hold.Here && !hold.Lapsed {
		return "working here", display.RoleMuted
	}
	served := result.Next != nil && task.ID == *result.Next
	if !served && entry.Reason == nil {
		return "", display.RoleMuted
	}
	return next.Verdict(entry, served)
}

func (result Result) startedVerdict(task issues.OverviewTask) string {
	verdict := result.baseStartedVerdict(task)
	if waiver := decisionview.LatestWaiver(result.approvals[task.ID].Waivers); waiver != nil && !waiver.Current {
		verdict += " · stale waiver"
	}
	return verdict
}

func (result Result) baseStartedVerdict(task issues.OverviewTask) string {
	if receipt := result.epicMerges[task.ID]; receipt != nil {
		if task.Status == "in_epic" {
			return display.StateText(task.Status)
		}
		if receipt.Observation == nil {
			return "epic merge awaiting GitHub observation"
		}
		if receipt.Observation.State == "CLOSED" {
			return "epic merge PR closed without merging"
		}
		return "epic merge requires reconciliation"
	}
	if merge := result.merges[task.ID]; merge != nil && merge.Summary() != "" {
		return merge.Summary()
	}
	entry := result.entries[task.ID]
	if kept := entry.Kept; kept != nil {
		if kept.Mode == "rework" {
			return "rework in " + filepath.Base(kept.Worktree)
		}
		if kept.Mode == "review" {
			return "in review"
		}
		if kept.Mode == "waiting" {
			if answer := result.answers[task.ID]; answer != nil {
				return "ready to resume · answered by " + answer.Actor
			}
			return "waiting for you"
		}
		return "interrupted in " + filepath.Base(kept.Worktree)
	}
	return display.StateText(task.Status)
}
