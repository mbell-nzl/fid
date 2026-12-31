// Package holdwork implements session commands on lean holds under the
// shared journal lock. Every command names the exact hold or takeover task.
package holdwork

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/persondecision"
	"github.com/mbell-nzl/fid/internal/policy"
)

type Options struct {
	WorkspaceRoot                                 string
	MigrationsFS                                  fs.FS
	HoldID, TaskID, Actor, Reason, IdempotencyKey string
	PR, Question, Answer, Model, FindingID        string
	ExpectedRunID                                 *string
	Rounds                                        int64
	Clock                                         func() time.Time
	Context                                       context.Context
	Runner                                        github.Runner
}

type Result struct {
	Fields              map[string]any
	EventID, OccurredAt string
	Worktree            string
}

type Refusal struct {
	Code, TaskID, Message string
	Details               map[string]any
}

func (err *Refusal) Error() string { return err.Message }

type writeContext struct {
	options Options
	lock    *journal.WriteLock
	conn    *sql.DB
	now     time.Time
}

func write(options Options, operation string, build func(writeContext) (journal.Event, map[string]any, error)) (Result, error) {
	set := policy.WorkSet
	if operation == "task.takeover" || operation == "finding.close" || operation == "task.accept" || operation == "task.rework-allow" {
		set = policy.PersonDecisions
	}
	if !policy.Allows(options.Actor, set) {
		return Result{}, &persondecision.DeniedError{Actor: options.Actor}
	}
	var result Result
	err := journal.WithLock(options.WorkspaceRoot, journal.LockOwner{Command: "fid " + operation}, func(lock *journal.WriteLock) error {
		if _, err := journal.EnsureProjectionFreshWithLock(lock, options.MigrationsFS); err != nil {
			return err
		}
		conn, err := fiddb.Open(filepath.Join(config.LedgerDir(options.WorkspaceRoot), config.DatabaseFileName))
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		var request journal.IdempotencyRequest
		if options.IdempotencyKey != "" {
			request, err = idempotencyRequest(options, operation)
			if err != nil {
				return err
			}
			outcome, found, err := journal.ReplayIdempotent(conn, request)
			if err != nil {
				return err
			}
			if found {
				if operation == "finding.close" {
					if err := journal.ValidateFindingCloseRetry(conn, outcome.ResultJSON, options.FindingID, outcome.EntityID); err != nil {
						return err
					}
				}
				result, err = decodeResult(outcome.ResultJSON, outcome.EventID, operation)
				return err
			}
		}
		now := time.Now()
		if options.Clock != nil {
			now = options.Clock()
		}
		now = now.UTC().Truncate(time.Second)
		event, fields, err := build(writeContext{options, lock, conn, now})
		if err != nil {
			return err
		}
		if event.EventType == "" {
			result = Result{Fields: fields}
			return nil
		}
		actorType, actorID, _ := strings.Cut(options.Actor, ":")
		event.EventSchema = journal.EventSchemaV2
		event.CommandName = operation
		event.OccurredAt = now
		event.ActorV2 = journal.EventActor{ActorID: actorID, ActorType: actorType, Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"}
		event.Aggregate.Sequence, err = journal.NextAggregateSequence(filepath.Join(config.LedgerDir(options.WorkspaceRoot), "journal"), event.Aggregate)
		if err != nil {
			return err
		}
		worktree := ""
		if operation == "task.answer" {
			if err := conn.QueryRow(`SELECT worktree_root FROM holds WHERE task_id=? AND (ended_at IS NULL OR kept=1)`, options.TaskID).Scan(&worktree); err != nil {
				return fmt.Errorf("read answer worktree: %w", err)
			}
		}
		if options.IdempotencyKey == "" {
			appended, err := journal.CommitEvent(lock, conn, event)
			if err != nil {
				return err
			}
			result = Result{Fields: fields, EventID: appended.EventID, OccurredAt: holdsTimestamp(now), Worktree: worktree}
			return nil
		}
		raw, err := journal.MarshalCanonicalJSON(map[string]any{"fields": fields, "occurred_at": holdsTimestamp(now), "replayed": false, "worktree": worktree})
		if err != nil {
			return err
		}
		outcome, err := journal.CommitIdempotent(lock, conn, request, event, func(journal.Event) (journal.IdempotencyMutation, error) {
			return journal.IdempotencyMutation{EntityID: event.Aggregate.ID, ResultJSON: string(raw)}, nil
		})
		if err != nil {
			return err
		}
		result, err = decodeResult(outcome.ResultJSON, outcome.EventID, operation)
		return err
	})
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", operation, err)
	}
	return result, nil
}

func holdsTimestamp(now time.Time) string { return now.UTC().Format(time.RFC3339) }

func decodeResult(raw, eventID, operation string) (Result, error) {
	if operation == "task.start" {
		if err := journal.ValidateTaskStartResult(raw); err != nil {
			return Result{}, err
		}
	}
	if operation == "task.handoff" {
		if err := journal.ValidateHandoffResult(raw); err != nil {
			return Result{}, err
		}
	}
	var stored struct {
		Fields     map[string]any `json:"fields"`
		OccurredAt string         `json:"occurred_at"`
		Worktree   string         `json:"worktree"`
	}
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return Result{}, fmt.Errorf("decode hold result: %w", err)
	}
	return Result{Fields: stored.Fields, EventID: eventID, OccurredAt: stored.OccurredAt, Worktree: stored.Worktree}, nil
}

func idempotencyRequest(options Options, operation string) (journal.IdempotencyRequest, error) {
	cfg, err := config.ReadProjectConfig(filepath.Join(config.LedgerDir(options.WorkspaceRoot), config.ConfigFileName))
	if err != nil {
		return journal.IdempotencyRequest{}, err
	}
	request := map[string]any{}
	if options.Reason != "" {
		request["reason"] = options.Reason
	}
	if operation == "task.takeover" && options.Model != "" {
		request["model"] = options.Model
	}
	names := map[string]string{"model": "--model", "reason": "--reason", "hold": "--hold", "task": "task"}
	if operation == "hold.park" || operation == "task.start" || operation == "task.handoff" {
		request["hold"] = options.HoldID
		if operation == "hold.park" {
			request["mode"] = "interrupted"
		}
		if options.Question != "" {
			delete(request, "mode")
			request["question"] = options.Question
			names["question"] = "--waiting"
		}
		names["mode"] = "--interrupted"
	} else {
		request["task"] = options.TaskID
	}
	if operation == "finding.close" {
		delete(request, "task")
		request["finding"] = options.FindingID
		names["finding"] = "finding"
	}
	if operation == "task.answer" {
		request["answer"] = options.Answer
		names["answer"] = "text"
	}
	if operation == "task.handoff" {
		request["pr"], names["pr"] = options.PR, "--pr"
		if options.ExpectedRunID != nil {
			request["run_id"], names["run_id"] = *options.ExpectedRunID, "--run-id"
		}
	}
	digest, fields, err := journal.ComputeRequestDigest(map[string]any{"actor": options.Actor, "operation": operation, "project_id": cfg.ProjectID, "request": request}, options.Actor, names)
	return journal.IdempotencyRequest{OperationScope: operation + ":" + cfg.ProjectID, IdempotencyKey: options.IdempotencyKey, RequestDigest: digest, RequestFieldDigests: fields}, err
}
