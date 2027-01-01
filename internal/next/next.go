// Package next assembles fid next: the order fid walks to hand a worktree
// its next task, why it passes over each task ahead, and, with --claim, the
// hold that takes the task. Text and JSON are both rendered from one
// Result.
package next

import (
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/modelid"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/policysnapshot"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/mbell-nzl/fid/internal/questions"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reworkrecord"
)

type Options struct {
	WorkspaceRoot string
	MigrationsFS  fs.FS
	// Clock reads the time, in the zone the text shows. fid next reads it
	// once, just before it walks the order: after refreshing the
	// projection, and with --claim under the write lock, so a hold that
	// lapses while fid waits for the lock is read as lapsed.
	Clock func() time.Time
	// Actor takes the task, as agent:<id> or human:<id>; fid next --claim.
	Actor string
	Model string
	// Epic limits every kind of work to tasks in this epic; empty is unscoped.
	Epic            string
	inspectConflict func(root, handoff, head string, target *epicrecord.TaskTarget) (policy.Source, *defaultconflict.Evidence, error)
}

// Result is what fid next shows. Hold and Event are set only when --claim
// takes or keeps a hold; the rest serves the text.
type Result struct {
	// stoppedRun identifies the task occupying this worktree when the run
	// cannot proceed, even if other tasks remain ready in the queue.
	stoppedRun *issues.WorkTask
	// Lanes includes every open task, including started tasks outside Queue.
	Lanes map[string]*string
	// Blockers includes every open task's outstanding blockers after applying
	// the current-run exception, including started tasks outside Queue.
	Blockers map[string][]string
	// Observations belong to this read's projection snapshot. Status reuses
	// them for its approval display and actions; they are never persisted.
	Observations map[string]ReviewObservation
	// LatestQuestions includes tasks without a current or kept hold.
	// Status reuses the planner's read of this history.
	LatestQuestions map[string]questions.Question
	JudgeRework     *epicrun.JudgeReturn
	CheckPathRework *epicrun.CheckPathReturn
	CIFailure       *mergerecord.CIFailure
	Rework          *defaultconflict.Evidence
	ReworkUnchanged *bool
	Unavailable     string
	Review          *doneeval.ReviewWork
	Questions       []questions.Question
	Waiting         *Waiting
	Answer          *questions.Answer
	ReworkAllowance *reworkrecord.Allowance
	Kind            string
	Worktree        string
	Hold            *holds.Hold
	Task            *issues.OverviewTask
	Target          *epicrecord.TaskTarget
	Queue           []Entry
	Event           *Event
	Now             time.Time
	// Served indexes the task handed out in Queue, or is -1.
	Served int
	// Claimed says the result is fid next --claim's.
	Claimed bool
	// Epic is the served task's epic, if it has one.
	Epic *issues.WorkEpic
	// Interrupted is this worktree's lapsed hold that a resume carries on
	// from.
	Interrupted *holds.Kept
}

type Waiting struct {
	Kind       string `json:"kind"`
	TaskID     string `json:"task_id"`
	QuestionID string `json:"question_id,omitempty"`
	Question   string `json:"question,omitempty"`
}

// Event is the hold-taking Event, or the run-binding Event when a live hold
// is first bound to a run.
type Event struct {
	ID         string
	OccurredAt time.Time
}

// DeniedActorError refuses an actor whose type takes no tasks: service
// actors get nothing for now (ADR-0014, trust by actor type).
type DeniedActorError struct{ Actor string }

func (err *DeniedActorError) Error() string {
	return fmt.Sprintf("actor %s can't take tasks", err.Actor)
}

// CheckActor refuses an actor that may not take a task. Agents and humans
// may.
func CheckActor(actor string) error {
	if policy.Allows(actor, policy.WorkSet) {
		return nil
	}
	return &DeniedActorError{Actor: actor}
}

// Read is fid next without --claim: what this worktree would be handed. It
// records nothing.
func Read(options Options) (Result, error) {
	if _, err := journal.EnsureProjectionFresh(options.WorkspaceRoot, options.MigrationsFS); err != nil {
		return Result{}, fmt.Errorf("read next: %w", err)
	}
	conn, err := openProjection(options.WorkspaceRoot)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = conn.Close() }()
	result, _, err := assemble(conn, options, options.Clock())
	return result, err
}

// Claim is fid next --claim: it takes the task Read would hand out as a
// hold, ending this worktree's earlier hold and any lapsed hold on the task,
// in one Event under the write lock. A live hold here is returned as it is.
// Claiming already-started work also records a missing run binding before
// returning the hold.
func Claim(options Options) (Result, error) {
	if err := CheckActor(options.Actor); err != nil {
		return Result{}, err
	}
	if options.Model != "" && !modelid.Valid(options.Model) || strings.HasPrefix(options.Actor, "agent:") && options.Model == "" {
		return Result{}, fmt.Errorf("a model as <family>/<model> is required for an agent taking work")
	}
	var err error
	options, err = prepareConflicts(options)
	if err != nil {
		return Result{}, err
	}
	var result Result
	err = journal.WithLock(options.WorkspaceRoot, journal.LockOwner{Command: "fid next --claim --actor " + options.Actor}, func(lock *journal.WriteLock) error {
		if _, err := journal.EnsureProjectionFreshWithLock(lock, options.MigrationsFS); err != nil {
			return err
		}
		conn, err := openProjection(options.WorkspaceRoot)
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		loaded, err := policy.Load(options.WorkspaceRoot)
		if err != nil {
			return err
		}
		var planned order
		if result, planned, err = assemble(conn, options, options.Clock()); err != nil {
			return err
		}
		result.Claimed = true
		if err := policysnapshot.Ensure(lock, conn, loaded, result.Now); err != nil {
			return err
		}
		return take(lock, conn, options, &result, planned)
	})
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

func openProjection(root string) (*sql.DB, error) {
	conn, err := fiddb.Open(filepath.Join(config.LedgerDir(root), config.DatabaseFileName))
	if err != nil {
		return nil, fmt.Errorf("open projection: %w", err)
	}
	return conn, nil
}

// ReadFrom walks the existing planner using the caller's projection snapshot.
// It neither refreshes the projection nor records anything.
func ReadFrom(conn reviewrecord.Queryer, options Options) (Result, error) {
	result, _, err := assemble(conn, options, options.Clock())
	return result, err
}

// assemble walks the order at now.
func assemble(conn reviewrecord.Queryer, options Options, now time.Time) (Result, order, error) {
	if err := validateScope(conn, options.Epic); err != nil {
		return Result{}, order{}, err
	}
	work, err := issues.ReadWork(conn, options.WorkspaceRoot)
	if err != nil {
		return Result{}, order{}, fmt.Errorf("read next: %w", err)
	}
	open, latest, err := holds.Open(conn)
	if err != nil {
		return Result{}, order{}, fmt.Errorf("read next: %w", err)
	}
	reviews, err := readReviews(conn, options, work, now)
	if err != nil {
		return Result{}, order{}, err
	}
	planned := planInScope(work, open, project.WorktreeID(options.WorkspaceRoot), now, reviews, options.Epic)
	result := Result{Kind: planned.kind, Worktree: options.WorkspaceRoot, Queue: planned.queue, Now: now,
		Served: planned.served, stoppedRun: planned.stoppedRun, Observations: map[string]ReviewObservation{}, LatestQuestions: latest}
	result.Lanes, err = readLanes(options.WorkspaceRoot, conn, work.Tasks, reviews)
	if err != nil {
		return Result{}, order{}, fmt.Errorf("read task lanes: %w", err)
	}
	result.Blockers = make(map[string][]string, len(work.Tasks))
	for _, task := range work.Tasks {
		result.Blockers[task.ID] = task.BlockedBy
	}
	for i := range result.Queue {
		result.Queue[i].Lane = result.Lanes[result.Queue[i].ID]
	}
	for task, candidate := range reviews {
		result.Observations[task] = candidate.observation
	}
	for _, hold := range open {
		if hold.Question != nil && hold.Question.ResolvedAt == nil {
			result.Questions = append(result.Questions, *hold.Question)
		}
	}
	if planned.served >= 0 {
		task := result.Queue[result.Served].OverviewTask
		result.Task = &task
		result.Target = result.Queue[result.Served].Target
		if planned.kind == KindRework {
			result.CheckPathRework = reviews[task.ID].checkPathReturn
		}
		if c := reviews[task.ID].conflict; planned.kind == KindRework && c != nil {
			result.Rework = &c.Evidence
		} else if planned.kind == KindRework && result.Target == nil {
			result.Rework, err = readDefaultConflict(conn, planned.own.ID)
			if err != nil {
				return Result{}, order{}, err
			}
		}
		if task.Status == "in_progress" && (planned.kind == KindResume || planned.kind == KindRework) {
			result.CIFailure, err = mergerecord.LatestCIFailure(conn, task.ID)
			if err != nil {
				return Result{}, order{}, err
			}
			if result.Target != nil {
				result.JudgeRework, err = epicrun.ReturnedJudge(conn, task.ID, *result.Target)
				if err == nil {
					result.CheckPathRework, err = epicrun.ReturnedCheckPath(conn, task.ID, *result.Target)
				}
				if err != nil {
					return Result{}, order{}, err
				}
			} else {
				var update *defaultconflict.Evidence
				update, result.ReworkUnchanged, err = observeDefaultUpdate(options.WorkspaceRoot, conn, task.ID)
				if err != nil {
					return Result{}, order{}, err
				}
				if result.Rework == nil {
					result.Rework = update
				}
			}
		}
		if planned.kind == KindReview || planned.kind == KindJudge {
			result.Review = reviews[task.ID].work
		}
		_, result.ReworkAllowance, err = reworkrecord.Allowances(conn, task.ID, 0)
		if err != nil {
			return Result{}, order{}, err
		}
		result.Answer = latest[task.ID].Answer
		if epic, found := work.Epics[epicOf(task)]; found {
			result.Epic = &epic
		}
	}
	if planned.ownReview != nil && reviews[planned.ownReview.TaskID].work == nil {
		result.Waiting = &Waiting{Kind: "review", TaskID: planned.ownReview.TaskID}
	} else if planned.own != nil && reviews[planned.own.TaskID].observation.BehindLimit != nil && reviews[planned.own.TaskID].observation.BehindLimit.Reached() {
		result.Waiting = &Waiting{Kind: "default-behind-cap", TaskID: planned.own.TaskID}
	} else if planned.own != nil && reviews[planned.own.TaskID].capped {
		result.Waiting = &Waiting{Kind: "rework-cap", TaskID: planned.own.TaskID}
	} else if planned.own != nil && planned.own.InReview() && !reviews[planned.own.TaskID].returnsToBuilder() {
		result.Unavailable = reviews[planned.own.TaskID].unavailable
		result.Waiting = &Waiting{Kind: "review", TaskID: planned.own.TaskID}
	} else if planned.own != nil && planned.own.Question != nil {
		q := planned.own.Question
		if q.ResolvedAt == nil {
			result.Waiting = &Waiting{ReasonWaitingForYou, q.TaskID, q.ID, q.Text}
		}
	}
	if planned.kind == KindResume && !planned.own.Live(now) && result.Answer == nil {
		result.Interrupted = holds.DescribeKept(*planned.own, planned.own.WorktreeID, now)
	}
	return result, planned, nil
}

// take records or reuses the hold on the served task at the time the order
// was walked, with any first run binding for the task.
func take(lock *journal.WriteLock, conn *sql.DB, options Options, result *Result, planned order) error {
	if planned.kind == KindNone {
		return nil
	}
	if planned.kind == KindReview || planned.kind == KindJudge {
		return takeReview(lock, conn, options, result, planned.reviews[result.Task.ID])
	}
	if planned.kind == KindResume && planned.own.Live(result.Now) {
		result.Hold = planned.own
		return bindClaimTarget(lock, conn, options, result)
	}
	if planned.kind == KindRework && planned.own.InReview() {
		if candidate := planned.reviews[result.Task.ID]; candidate.returnRound != "" || candidate.checkPathReturn != nil {
			if err := returnReview(lock, conn, options, result, candidate); err != nil {
				return err
			}
		} else if result.Rework != nil {
			if err := returnDefaultConflict(lock, conn, options, result, planned); err != nil {
				return err
			}
		}
	}
	ended := map[string]bool{}
	var replaces *string
	if planned.own != nil {
		ended[planned.own.ID] = true
		if planned.kind == KindResume || planned.kind == KindRework {
			replaces = &planned.own.ID
		}
	}
	if previous, held := planned.held[result.Task.ID]; held {
		ended[previous.ID] = true
	}
	id, err := holds.NewID(conn)
	if err != nil {
		return err
	}
	hold := holds.New(id, result.Task.ID, project.WorktreeID(options.WorkspaceRoot), options.WorkspaceRoot, options.Actor, result.Now, replaces)
	hold.Model = options.Model
	effects := []journal.Effect{}
	for _, previous := range sortedKeys(ended) {
		current, err := holds.CurrentByID(conn, previous)
		if err != nil {
			return err
		}
		effects = append(effects, current.Release(holds.EndReplaced, hold.Since))
	}
	actorType, actorID, _ := strings.Cut(options.Actor, ":")
	appended, err := journal.CommitEvent(lock, conn, journal.Event{EventSchema: journal.EventSchemaV2, EventType: "hold.taken", OccurredAt: hold.Since,
		ActorV2:   journal.EventActor{ActorID: actorID, ActorType: actorType, Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"},
		Aggregate: journal.Aggregate{ID: hold.ID, Sequence: 1, Type: "hold"}, CommandName: "next.claim", Effects: append(effects, hold.Insert())})
	if err != nil {
		return fmt.Errorf("take hold: %w", err)
	}
	result.Hold, result.Event = &hold, &Event{ID: appended.EventID, OccurredAt: appended.OccurredAt}
	// The queue shows the holds as the Event left them.
	for index, entry := range result.Queue {
		if entry.Working != nil && ended[entry.Working.HoldID] {
			result.Queue[index].Working = nil
		}
	}
	result.Queue[result.Served].Kept = nil
	result.Queue[result.Served].Working = working(hold, hold.WorktreeID, result.Now)
	return bindClaimTarget(lock, conn, options, result)
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Fields is the result as the next.get or next.claim JSON result. hold is
// set only by --claim; epic is the served task's, with its progress as fid
// status gives it.
func (result Result) Fields() map[string]any {
	var hold, epic any
	if result.Hold != nil {
		hold = map[string]any{"id": result.Hold.ID, "task_id": result.Hold.TaskID, "actor": result.Hold.Actor, "model": result.Hold.Model,
			"since": holds.Timestamp(result.Hold.Since), "last_heartbeat_at": holds.Timestamp(result.Hold.LastHeartbeat()), "expires_at": holds.Timestamp(result.Hold.ExpiresAt), "replaces": result.Hold.Replaces}
	}
	if result.Epic != nil {
		epic = map[string]any{"id": result.Epic.ID, "title": result.Epic.Title, "summary": result.Epic.Summary, "progress": result.Epic.Progress}
	}
	fields := map[string]any{"waiting": result.Waiting, "answer": result.Answer, "kind": result.Kind, "worktree": result.Worktree, "hold": hold, "task": result.Task, "epic": epic, "queue": result.Queue}
	if result.Target != nil {
		fields["target"] = result.Target
	}
	if result.ReworkUnchanged != nil {
		fields["rework_fingerprint_unchanged"] = *result.ReworkUnchanged
	}
	if result.CheckPathRework != nil {
		fields["check_path_rework"] = result.CheckPathRework
	}
	if result.JudgeRework != nil {
		fields["judge_rework"] = result.JudgeRework
	}
	if result.CIFailure != nil {
		fields["ci_failure"] = result.CIFailure
	}
	if result.Rework != nil {
		fields["rework"] = result.Rework
	}
	if result.Unavailable != "" {
		fields["rework_unavailable"] = result.Unavailable
	}
	if result.ReworkAllowance != nil {
		fields["rework_allowance"] = result.ReworkAllowance
	}
	if result.Review != nil {
		fields["review"] = result.Review
	}
	return fields
}
