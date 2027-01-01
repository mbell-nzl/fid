package next

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/project"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reworkrecord"
)

type reviewCandidate struct {
	observation     ReviewObservation
	conflict        *defaultconflict.Record
	returnRound     string
	checkPathReturn *epicrun.CheckPathReturn
	unavailable     string
	work            *doneeval.ReviewWork
	claim           *reviewrecord.Claim
	built           bool
	capped          bool
}

// ReviewObservation retains the local observations made while selecting work.
// Err is the review gatherer's error, independent of judge or merge availability.
type ReviewObservation struct {
	Snapshot       doneeval.Snapshot
	Err            error
	Conflict       *defaultconflict.Evidence
	BehindLimit    *defaultconflict.UpdateLimit
	ReworkLimit    *doneeval.ReworkLimit
	MergeInspected bool
	// EpicMergeReconciliation means selection stopped before gathering reviews.
	EpicMergeReconciliation bool
}

func readReviews(conn reviewrecord.Queryer, options Options, work issues.Work, now time.Time) (map[string]reviewCandidate, error) {
	claims, err := reviewrecord.Claims(conn)
	if err != nil {
		return nil, err
	}
	reviews := map[string]reviewCandidate{}
	for _, task := range work.Tasks {
		if task.Status == "in_progress" {
			limit, err := doneeval.ReadReworkLimit(conn, task.ID)
			if err != nil {
				return nil, err
			}
			if limit != nil && limit.Reached() {
				reviews[task.ID] = reviewCandidate{capped: true}
			}
		}
		if task.Status != "in_review" {
			continue
		}

		if task.Target != nil {
			receipt, err := epicmerge.TaskReceipt(conn, task.ID)
			if err != nil {
				return nil, err
			}
			if receipt != nil && receipt.Attempt.Permit.Request.Target == *task.Target {
				reviews[task.ID] = reviewCandidate{
					observation: ReviewObservation{EpicMergeReconciliation: true},
					unavailable: "epic merge attempt " + receipt.Attempt.ID + " requires reconciliation",
				}
				continue
			}
		}
		s, err := doneeval.GatherReviews(options.WorkspaceRoot, conn, task.ID, nil)
		candidate := reviewCandidate{observation: ReviewObservation{Snapshot: s, Err: err}}
		for _, c := range claims {
			if s.Handoff != nil && c.TaskID == task.ID && c.HandoffID == s.Handoff.ID && c.EndedAt == nil && c.ExpiresAt > holds.Timestamp(now) {
				candidate.claim = &c
			}
		}
		if err != nil {
			// Keep an existing reviewer's worktree occupied even when its
			// comparison objects are unavailable. Never start another task.
			if _, ok := err.(*fingerprint.Failure); ok {
				candidate.unavailable = err.Error()
				reviews[task.ID] = candidate
				continue
			}
			return nil, err
		}
		// A hand-off from ordinary work or a previous run cannot supply
		// review or judge work for the current run. Keep any existing
		// reservation occupied, but offer no work against that hand-off.
		if task.Target != nil && (s.Handoff == nil || !task.Target.Equal(s.Handoff.Target)) {
			candidate.unavailable = fmt.Sprintf("%s requires a hand-off targeting %s under run %s", task.ID, task.Target.Branch, task.Target.RunID)
			reviews[task.ID] = candidate
			continue
		}
		if task.Target != nil && task.RunState == "current" {
			run, err := epicrun.ForTask(conn, task.ID)
			if err != nil {
				return nil, err
			}
			if run == nil || !run.Target().Equal(task.Target) {
				return nil, fmt.Errorf("task %s has no matching epic run", task.ID)
			}
			problem, hard, err := epicrun.ReadPathProblem(conn, options.WorkspaceRoot, *run, *s.Handoff)
			if err != nil {
				candidate.unavailable = err.Error()
				reviews[task.ID] = candidate
				continue
			}
			if problem != nil {
				candidate.unavailable = problem.Reason
				available, err := journal.ReviewReturnAvailable(conn, *s.Handoff, now)
				if err != nil {
					return nil, err
				}
				if available && !hard {
					candidate.checkPathReturn = problem
				}
				reviews[task.ID] = candidate
				continue
			}
		}
		if task.Target != nil {
			for _, round := range s.Rounds {
				if round.Current && round.Stream == "judge" && round.Verdict == "HOLD" {
					candidate.unavailable = "judge HOLD: " + round.Reason
					break
				}
			}
			if candidate.unavailable != "" {
				reviews[task.ID] = candidate
				continue
			}
		}
		candidate.work = doneeval.DueReview(s)
		followup, err := doneeval.ReadReviewFollowup(conn, s)
		if err != nil {
			return nil, err
		}
		if followup != nil {
			if err := candidate.selectFollowup(conn, followup, now); err != nil {
				return nil, err
			}
		}
		if followup == nil && candidate.work == nil && s.Handoff != nil {
			fp := s.Fingerprint
			if fp.Algorithm == "" {
				fp, err = reviewrecord.ReviewFingerprint(options.WorkspaceRoot, conn, task.ID, s.Handoff.Base, s.Handoff.Head)
				if err != nil {
					candidate.unavailable = err.Error()
					reviews[task.ID] = candidate
					continue
				}
			}
			candidate.observation.Snapshot.Fingerprint = fp
			due, err := reviewrecord.JudgeDue(conn, *s.Handoff, reviewrecord.Bind(fp))
			if err != nil {
				return nil, err
			}
			if due {
				candidate.work = &doneeval.ReviewWork{Stream: "judge", RequiredProfiles: []string{"merge"}}
				candidate.work.Handoff.ID, candidate.work.Handoff.PR, candidate.work.Handoff.Head, candidate.work.Handoff.Base = s.Handoff.ID, s.Handoff.PR, s.Handoff.Head, s.Handoff.Base
			}
		}
		awaiting, err := doneeval.AwaitingMerge(conn, s)
		if err != nil {
			return nil, err
		}
		if awaiting && task.Target != nil && task.RunState == "current" {
			candidate.inspectEpicTarget(options, task.Target)
		}
		if awaiting && task.Target == nil {
			inspect := options.inspectConflict
			if inspect == nil {
				inspect = defaultconflict.InspectTarget
			}
			_, evidence, err := inspect(options.WorkspaceRoot, s.Handoff.ID, s.Handoff.Head, nil)
			candidate.observation.MergeInspected = true
			if err == nil && evidence == nil {
				candidate.conflict, err = defaultBehind(options, conn, candidate.observation.Snapshot)
				if candidate.conflict != nil {
					evidence = &candidate.conflict.Evidence
				}
			}
			candidate.observation.Conflict = evidence
			if candidate.conflict != nil && candidate.conflict.Cause == "default-behind" {
				count, limitErr := reviewrecord.BehindUpdateCount(conn, *s.Handoff, reviewrecord.Bind(candidate.observation.Snapshot.Fingerprint))
				if limitErr != nil {
					return nil, limitErr
				}
				cap, _, limitErr := reworkrecord.Allowances(conn, task.ID, candidate.conflict.Policy.BehindUpdateCap())
				if limitErr != nil {
					return nil, limitErr
				}
				candidate.observation.BehindLimit = &defaultconflict.UpdateLimit{Count: count, Cap: cap}
			}
			if err != nil {
				candidate.unavailable = err.Error()
			}
			if evidence != nil && candidate.conflict == nil {
				fp := s.Fingerprint
				// Routine work may require no reviews, so the shared reader has no
				// binding yet. A conflict still needs a complete historical receipt.
				if fp.Algorithm == "" {
					fp, err = fingerprint.Compute(options.WorkspaceRoot, s.Handoff.Base, s.Handoff.Head)
				}
				if err != nil {
					candidate.unavailable = err.Error()
				} else {
					candidate.conflict = &defaultconflict.Record{Evidence: *evidence, Binding: fp}
				}
			}
		}
		if candidate.work != nil && candidate.work.Stream == "judge" && candidate.conflict != nil {
			candidate.work = nil
		}
		if options.Actor != "" {
			candidate.built, err = reviewrecord.BuiltBy(conn, task.ID, options.Actor)
			if err == nil && candidate.work != nil && candidate.work.Stream == "judge" {
				var independent bool
				independent, err = reviewrecord.JudgeIndependent(conn, task.ID, options.Actor, "")
				candidate.built = !independent
			}
			if err != nil {
				return nil, err
			}
		}

		if candidate.claim != nil && options.Actor != "" && candidate.claim.Actor != options.Actor && candidate.claim.WorktreeID == project.WorktreeID(options.WorkspaceRoot) {
			candidate.work = nil
		}
		reviews[task.ID] = candidate
	}
	return reviews, nil
}

// Run work never enters the ordinary default-return path. Observe its target
// for the builder's waiting diagnostic while the epic reconciliation and
// merge permission own any subsequent action.
func (candidate *reviewCandidate) inspectEpicTarget(options Options, target *epicrecord.TaskTarget) {
	h := candidate.observation.Snapshot.Handoff
	inspect := options.inspectConflict
	if inspect == nil {
		inspect = defaultconflict.InspectTarget
	}
	source, evidence, err := inspect(options.WorkspaceRoot, h.ID, h.Head, target)
	candidate.observation.MergeInspected = true
	candidate.observation.Conflict = evidence
	switch {
	case err != nil:
		candidate.unavailable = err.Error()
	case evidence != nil:
		candidate.unavailable = fmt.Sprintf("PR conflicts with %s: %q", source.Ref, evidence.ConflictingPaths)
	case h.Base != source.Commit:
		candidate.unavailable = "PR base is behind " + source.Ref
	}
	if candidate.unavailable != "" && candidate.work != nil && candidate.work.Stream == "judge" {
		candidate.work = nil
	}
}

// Preserve an already-running review. Otherwise the earlier CHANGES round
// either earns a fresh review from newly recorded evidence or returns to build.
func (c *reviewCandidate) selectFollowup(conn reviewrecord.Queryer, followup *doneeval.ReviewFollowup, now time.Time) error {
	if c.claim != nil {
		if followup.Review != nil && followup.Review.Stream == c.claim.Stream {
			c.work = followup.Review
		} else if c.work == nil || c.work.Stream != c.claim.Stream {
			c.work = nil
		}
		return nil
	}
	c.work = followup.Review
	if c.work != nil {
		return nil
	}
	s := c.observation.Snapshot
	available, err := journal.ReviewReturnAvailable(conn, *s.Handoff, now)
	if err != nil || !available {
		return err
	}
	c.returnRound = followup.RoundID
	limit, err := doneeval.ReworkLimitForHandoff(conn, s)
	if err != nil {
		return err
	}
	c.observation.ReworkLimit = limit
	c.capped = limit != nil && limit.Reached()
	return nil
}

func (c reviewCandidate) returnsToBuilder() bool {
	return c.conflict != nil || c.returnRound != "" || c.checkPathReturn != nil
}

func returnReview(lock *journal.WriteLock, conn *sql.DB, options Options, result *Result, candidate reviewCandidate) error {
	var event journal.Event
	var err error
	h := *candidate.observation.Snapshot.Handoff
	if candidate.checkPathReturn != nil {
		event, err = journal.EpicCheckReturnEvent(conn, h, *candidate.checkPathReturn, options.Actor, result.Now)
	} else {
		event, err = journal.ReviewReturnEvent(conn, h, candidate.returnRound, options.Actor, result.Now)
	}
	if err != nil {
		return err
	}
	if _, err := journal.CommitEvent(lock, conn, event); err != nil {
		return err
	}
	result.Task.Status = "in_progress"
	result.Queue[result.Served].Status = "in_progress"
	return nil
}

func claimHold(c reviewrecord.Claim) *holds.Hold {
	since, _ := time.Parse(time.RFC3339, c.Since)
	expires, _ := time.Parse(time.RFC3339, c.ExpiresAt)
	heartbeat, _ := time.Parse(time.RFC3339, c.LastHeartbeatAt)
	return &holds.Hold{ID: c.ID, TaskID: c.TaskID, WorktreeID: c.WorktreeID, Worktree: c.Worktree, Actor: c.Actor, Model: c.Model, Since: since, ExpiresAt: expires, LastHeartbeatAt: heartbeat}
}

func takeReview(lock *journal.WriteLock, conn *sql.DB, options Options, result *Result, candidate reviewCandidate) error {
	if candidate.claim != nil {
		result.Hold = claimHold(*candidate.claim)
		return nil
	}
	id, err := journal.GenerateID("RCL", func(id string) (bool, error) {
		var n int
		err := conn.QueryRow(`SELECT count(*) FROM review_claims WHERE id=?`, id).Scan(&n)
		return n != 0, err
	})
	if err != nil {
		return err
	}
	fp, err := reviewrecord.ReviewFingerprint(options.WorkspaceRoot, conn, result.Task.ID, result.Review.Handoff.Base, result.Review.Handoff.Head)
	if err != nil {
		return err
	}
	binding, err := json.Marshal(fp)
	if err != nil {
		return err
	}
	h := holds.New(id, result.Task.ID, project.WorktreeID(options.WorkspaceRoot), options.WorkspaceRoot, options.Actor, result.Now, nil)
	h.Model = options.Model
	claims, err := reviewrecord.Claims(conn)
	if err != nil {
		return err
	}
	effects := []journal.Effect{}
	for _, c := range claims {
		if c.EndedAt == nil && (c.TaskID == h.TaskID || c.WorktreeID == h.WorktreeID) {
			effects = append(effects, journal.EndReviewClaim(c.ID, holds.Timestamp(result.Now)))
		}
	}
	effects = append(effects, journal.Effect{Op: "insert", Table: "review_claims", PK: map[string]any{"id": id}, Values: map[string]any{
		"task_id": h.TaskID, "handoff_id": result.Review.Handoff.ID, "stream": result.Review.Stream,
		"worktree_id": h.WorktreeID, "worktree_root": h.Worktree, "actor": h.Actor, "model": h.Model,
		"since": holds.Timestamp(h.Since), "expires_at": holds.Timestamp(h.ExpiresAt), "last_heartbeat_at": holds.Timestamp(h.Since), "ended_at": nil, "binding_json": string(binding),
	}})
	actorType, actorID, _ := strings.Cut(options.Actor, ":")
	actor := journal.EventActor{ActorID: actorID, ActorType: actorType, Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"}
	appended, err := journal.CommitEvent(lock, conn, journal.Event{EventSchema: journal.EventSchemaV2, EventType: "review.claimed", CommandName: "next.claim", OccurredAt: h.Since, ActorV2: actor, Aggregate: journal.Aggregate{ID: id, Type: "review-claim", Sequence: 1}, Effects: effects})
	if err != nil {
		return fmt.Errorf("reserve review: %w", err)
	}
	result.Hold, result.Event = &h, &Event{ID: appended.EventID, OccurredAt: appended.OccurredAt}
	result.Queue[result.Served].Working = working(h, h.WorktreeID, result.Now)
	return nil
}
