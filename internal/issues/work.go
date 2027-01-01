package issues

import (
	"errors"
	"fmt"
	"slices"

	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/issuestate"
	"github.com/mbell-nzl/fid/internal/workrecord"
)

// Work is what fid next orders: every epic, and the open tasks in fid
// status's order.
type Work struct {
	// Epics holds every epic, closed ones included, by ID.
	Epics map[string]WorkEpic
	// Tasks are the tasks that aren't completed or cancelled, started ones
	// included: an in-progress epic's, then a to-do epic's, then those no
	// open epic holds, each list by sequence, priority, creation and ID.
	Tasks []WorkTask
}

// WorkEpic is an epic as fid next reads it. BlockedBy lists its open
// blockers' IDs, in order.
type WorkEpic struct {
	ID             string
	Title          string
	Summary        *string
	Status         string
	StatusCategory string
	Unapproved     bool
	Sequential     bool
	Progress       Progress
	BlockedBy      []string
}

// WorkTask is a task in fid status's task shape. Unblocks says another open
// task waits on it, or an open epic with open tasks, which wait on it
// through their epic.
type WorkTask struct {
	OverviewTask
	Unblocks bool
	// UnacceptedBy names the agent creator while this work awaits a person.
	UnacceptedBy string
	Target       *epicrecord.TaskTarget
	RunState     string
	Repair       bool
	InCurrentRun bool // its verified task merge counts toward this run's sequence
}

// ReadWork reads the epics and open tasks from the projection on conn.
func ReadWork(conn epicplan.Queryer, roots ...string) (Work, error) {
	registry, err := issuestate.LoadFrom(conn)
	if err != nil {
		return Work{}, fmt.Errorf("read work: load workflow registry: %w", err)
	}
	blockers, err := openBlockers(conn, registry)
	if err != nil {
		return Work{}, err
	}
	epics, tasks, err := overviewRows(conn, registry, blockers)
	if err != nil {
		return Work{}, err
	}
	sequential, err := sequentialEpics(conn)
	if err != nil {
		return Work{}, err
	}
	work := Work{Epics: map[string]WorkEpic{}, Tasks: []WorkTask{}}
	for _, epic := range epics {
		approval, err := epicplan.Current(conn, epic.ID, roots...)
		if err != nil {
			return Work{}, err
		}
		work.Epics[epic.ID] = WorkEpic{ID: epic.ID, Title: epic.Title, Summary: epic.Summary, Status: epic.Status, StatusCategory: epic.StatusCategory,
			Unapproved: approval.State != "current", Sequential: sequential[epic.ID], BlockedBy: append([]string{}, blockers[epic.ID]...)}
	}
	waitedOn, begun := map[string]bool{}, map[string]bool{}
	for _, task := range tasks {
		if isOpen(task.StatusCategory) {
			waits := task.BlockedBy
			if epic, found := work.Epics[epicOf(task)]; found && isOpen(epic.StatusCategory) {
				waits = append(append([]string{}, waits...), epic.BlockedBy...)
			}
			for _, blocker := range waits {
				waitedOn[blocker] = true
			}
		}
		if epic, found := work.Epics[epicOf(task)]; found {
			epic.Progress.count(task.StatusCategory)
			work.Epics[epic.ID] = epic
			begun[epic.ID] = begun[epic.ID] || task.StatusCategory == "started" || task.StatusCategory == "completed"
		}
	}
	unaccepted, err := workrecord.Unaccepted(conn, roots...)
	if err != nil {
		return Work{}, err
	}
	runs, err := epicrun.ReadTaskRuns(conn)
	if err != nil {
		return Work{}, err
	}
	root := ""
	if len(roots) != 0 {
		root = roots[0]
	}
	runViews := map[string]*epicrun.View{}
	counted := map[string]string{}
	listed := map[string][]WorkTask{}
	rest := []WorkTask{}
	for _, task := range tasks {
		if !isOpen(task.StatusCategory) {
			continue
		}
		listedTask := WorkTask{OverviewTask: task, Unblocks: waitedOn[task.ID], UnacceptedBy: unaccepted[task.ID]}
		run, err := runs.ForTask(conn, task.ID, epicOf(task))
		if err != nil {
			return Work{}, err
		}
		if run != nil {
			repair, err := epicrun.ReadRepair(conn, task.ID)
			if err != nil {
				return Work{}, err
			}
			if repair != nil {
				listedTask.Repair = true
				listedTask.EpicID = &run.EpicID
			}
			view, found := runViews[run.ID]
			if !found {
				view, err = epicrun.Current(conn, root, run.EpicID)
				if err != nil {
					return Work{}, err
				}
				runViews[run.ID] = view
			}
			listedTask.Target, listedTask.RunState = run.Target(), "withdrawn"
			if view != nil && view.Run.ID == run.ID {
				listedTask.RunState = view.State
			}
			if listedTask.RunState == "current" && task.Status != "in_epic" {
				if err := epicrun.TaskSlot(conn, run.ID, task.ID); err != nil {
					var busy *epicrun.UpdateBusy
					if !errors.As(err, &busy) {
						return Work{}, err
					}
					listedTask.RunState = "updating"
				}
			}
			if listedTask.RunState == "current" {
				listedTask.UnacceptedBy = ""
				if task.Status == "in_epic" {
					listedTask.InCurrentRun, err = epicmerge.InRun(conn, run.ID, task.ID)
					if err != nil {
						return Work{}, err
					}
					if listedTask.InCurrentRun {
						counted[task.ID] = run.ID
					}
				}
			}
		}
		if epic, found := work.Epics[epicOf(listedTask.OverviewTask)]; found && isOpen(epic.StatusCategory) {
			if listedTask.Repair && !listedTask.InCurrentRun {
				listed[epic.ID] = append([]WorkTask{listedTask}, listed[epic.ID]...)
			} else {
				listed[epic.ID] = append(listed[epic.ID], listedTask)
			}
			continue
		}
		rest = append(rest, listedTask)
	}
	for _, state := range []string{EpicInProgress, EpicToDo} {
		for _, epic := range epics {
			if isOpen(epic.StatusCategory) && epicState(epic.StatusCategory, begun[epic.ID]) == state {
				work.Tasks = append(work.Tasks, listed[epic.ID]...)
			}
		}
	}
	work.Tasks = append(work.Tasks, rest...)
	// A task in the epic unblocks only other tasks targeting that same current
	// run. The global open-blocker inventory and completion counts stay open.
	for i := range work.Tasks {
		task := &work.Tasks[i]
		if task.Target != nil && task.RunState == "current" {
			task.BlockedBy = slices.DeleteFunc(task.BlockedBy, func(id string) bool { return counted[id] == task.Target.RunID })
		}
	}
	return work, nil
}

// isOpen reports whether an issue in category is neither completed nor
// cancelled.
func isOpen(category string) bool {
	return category != "completed" && category != "cancelled"
}

func epicOf(task OverviewTask) string {
	if task.EpicID == nil {
		return ""
	}
	return *task.EpicID
}

// sequentialEpics names the epics whose scheduling is sequential. Other
// epics, prioritised or with no scheduling, go by priority.
func sequentialEpics(conn fiddb.Queryer) (map[string]bool, error) {
	rows, err := conn.Query(`SELECT issue_id FROM epic_metadata WHERE scheduling = 'sequential'`)
	if err != nil {
		return nil, fmt.Errorf("query epic scheduling: %w", err)
	}
	defer closeIssueRows(rows)
	sequential := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan epic scheduling: %w", err)
		}
		sequential[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate epic scheduling: %w", err)
	}
	return sequential, nil
}
