package checkrun

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/mbell-nzl/fid/internal/checkread"
	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/checkrun/checkslots"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/holdwork"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/policysnapshot"
	"github.com/mbell-nzl/fid/internal/project"
)

type Options struct {
	WorkspaceRoot                          string
	MigrationsFS                           fs.FS
	HoldID, Actor, IdempotencyKey, Version string
	Names                                  []string
	Clock                                  func() time.Time
	Output                                 io.Writer
	Before                                 func(string) error
	After                                  func(checkrecord.Record) error
	Warning                                func(string) error
	Waiting                                func(string) error
	RenewInterval                          time.Duration
	// beforeWrite lets package tests schedule a competitor between lock acquisitions.
	beforeWrite func()
}

type execution struct {
	options   Options
	request   journal.IdempotencyRequest
	response  checkrecord.Response
	policy    policy.Loaded
	env       []string
	requestID string
}

func Run(ctx context.Context, options Options) (checkrecord.Response, error) {
	if options.Version == "" {
		options.Version = Version()
	}
	options.Names = append([]string{}, options.Names...)
	slices.Sort(options.Names)
	options.Names = slices.Compact(options.Names)
	if options.IdempotencyKey == "" {
		return checkrecord.Response{}, fmt.Errorf("check requires an idempotency key")
	}
	if !policy.Allows(options.Actor, policy.WorkSet) {
		return checkrecord.Response{}, &checkrecord.Refusal{Code: "authority-denied", Message: "checks require an agent or a person", Details: map[string]any{"actor_id": options.Actor, "operation": "check.execute", "required_actions": []string{"check.execute"}, "required_capabilities": []string{"check.execute"}}}
	}
	ex := execution{options: options, env: environment(), response: checkrecord.Response{Names: options.Names, CheckIDs: []string{}, Checks: []checkrecord.Summary{}, NotStarted: []string{}}}
	replayed := false
	replayRecords := []checkrecord.Record{}
	var first checkrecord.Record
	var slot *checkslots.Slot
	defer func() {
		if slot != nil {
			slot.Release()
		}
	}()
	admit := func(db store, observe func() (project.Observation, error)) error {
		var err error
		ex.request, err = db.request()
		if err != nil {
			return err
		}
		outcome, found, err := journal.ReplayIdempotent(db.conn, ex.request)
		if err != nil {
			return err
		}
		if found {
			replayed = true
			if err := json.Unmarshal([]byte(outcome.ResultJSON), &ex.response); err != nil {
				return fmt.Errorf("decode check retry: %w", err)
			}
			if !ex.response.Complete {
				return &checkrecord.Refusal{Code: "check-incomplete", TaskID: ex.response.TaskID, Message: "this check request never finished", Details: map[string]any{"check_ids": ex.response.CheckIDs}}
			}
			if options.Before != nil || options.After != nil {
				records, err := checkread.Read(db.conn, ex.response.TaskID)
				if err != nil {
					return err
				}
				for _, record := range records {
					if slices.Contains(ex.response.CheckIDs, record.Start.ID) {
						replayRecords = append(replayRecords, record)
					}
				}
			}
			return nil
		}
		configPath, err := config.UserConfigPath()
		if err != nil {
			return err
		}
		if _, err := config.ReadUserConfig(configPath); err != nil {
			return err
		}
		if err := db.current(); err != nil {
			return err
		}
		hold, err := holds.CurrentByID(db.conn, options.HoldID)
		if err != nil {
			return err
		}
		target, err := taskTarget(db, hold.TaskID)
		if err != nil {
			return err
		}
		if ex.response.TaskID != "" && !target.Equal(ex.response.Target) {
			return fmt.Errorf("task target changed while waiting for checks; retry check")
		}
		ex.response.TaskID, ex.response.Target = hold.TaskID, target
		var comparison policy.Comparison
		var repair *epicrun.Repair
		if len(options.Names) == 0 {
			if target != nil {
				repair, err = epicrun.ReadRepair(db.conn, hold.TaskID)
				if err != nil {
					return err
				}
			}
			comparison, _, err = epicrun.CompareTask(options.WorkspaceRoot, hold.TaskID, target, repair)
			if err != nil {
				return err
			}
		}
		ex.policy, err = policy.Load(options.WorkspaceRoot)
		if err != nil {
			return err
		}
		ex.options.Names = options.Names
		ex.response.ChangedPathBytes = nil
		if err := ex.validateTask(db, comparison.Paths); err != nil {
			return err
		}
		if len(options.Names) == 0 {
			if repair != nil {
				observation, err := observe()
				if err != nil {
					return err
				}
				if comparison.Head != observation.HeadOID {
					return checkrecord.RepositoryChanged("repair head changed during check selection")
				}
				ex.response.ChangedPathBytes = policy.PathBytes(comparison.Paths)
			}
			ex.options.Names, err = policy.Required(ex.policy.Effective, ex.response.Lane, hold.TaskID, comparison.Paths)
			if err != nil {
				return err
			}
			ex.response.Names = ex.options.Names
		}
		if len(ex.options.Names) == 0 {
			if err := policysnapshot.Ensure(db.lock, db.conn, ex.policy, db.now); err != nil {
				return err
			}
			return ex.empty(db)
		}
		if err := ex.previous(db, slot != nil); err != nil {
			return err
		}
		if slot == nil {
			_, err := observe()
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := slot.SetCheck(ex.options.Names[0]); err != nil {
			return err
		}
		// Reserve the key before releasing the lock used for retry lookup.
		// A competing invocation can only replay or observe an incomplete request.
		first.Start, err = ex.start(db, ex.options.Names[0], observe)
		return err
	}
	err := options.writeObserved(true, admit)
	if err == nil && !replayed && len(ex.options.Names) > 0 {
		slot, err = checkslots.Acquire(ctx, options.WorkspaceRoot, checkslots.Info{TaskID: ex.response.TaskID, Check: ex.options.Names[0], Worktree: options.WorkspaceRoot}, options.Waiting)
		if err == nil {
			err = options.writeObserved(true, admit)
		}
	}
	if err != nil {
		return ex.response, err
	}
	if replayed {
		for _, record := range replayRecords {
			if options.Before != nil {
				if err := options.Before(record.Start.Name); err != nil {
					return ex.response, err
				}
			}
			if options.After != nil {
				if err := options.After(record); err != nil {
					return ex.response, err
				}
			}
		}
		return ex.response, responseError(ex.response)
	}
	for index, name := range ex.options.Names {
		record := first
		if index > 0 {
			slot, err = checkslots.Acquire(ctx, options.WorkspaceRoot, checkslots.Info{TaskID: ex.response.TaskID, Check: name, Worktree: options.WorkspaceRoot}, options.Waiting)
			if err != nil {
				return ex.response, err
			}
			stopped := false
			err := options.writeObserved(false, func(db store, observe func() (project.Observation, error)) error {
				admission := db.current()
				if admission == nil {
					target, err := taskTarget(db, ex.response.TaskID)
					admission = err
					// A known unavailable run still has a target. A refusal
					// about a replacement run cannot complete the old request
					// as though that run were its own.
					if (err == nil || target != nil) && !target.Equal(ex.response.Target) {
						admission = fmt.Errorf("task target changed during checks; retry check")
					}
				}
				if admission == nil {
					admission = ex.previous(db, true)
				}
				if admission != nil {
					stopped = true
					return ex.stop(db, index, admission)
				}
				var err error
				record = checkrecord.Record{}
				record.Start, err = ex.start(db, name, observe)
				if captureFailureDetail(err) != "" {
					stopped = true
					return ex.stop(db, index, err)
				}
				return err
			})
			if err != nil {
				return ex.response, err
			}
			if stopped {
				return ex.response, responseError(ex.response)
			}
		}
		if options.Before != nil {
			if err := options.Before(name); err != nil {
				return ex.response, err
			}
		}
		process, err := ExecuteProcess(ctx, ProcessOptions{Root: options.WorkspaceRoot, Definition: record.Start.Definition, Environment: ex.env, Version: options.Version, Output: options.Output, RenewInterval: options.RenewInterval, Slot: slot,
			Started: func(process checkrecord.Process) error {
				return options.write(func(db store) error {
					event, err := db.event("check.process-started", record.Start.ID, []journal.Effect{{Op: "insert", Table: "check_processes", PK: map[string]any{"check_id": record.Start.ID}, Values: map[string]any{"process_json": encoded(process)}}})
					if err != nil {
						return err
					}
					_, err = journal.CommitEvent(db.lock, db.conn, event)
					return err
				})
			}, Renew: func() error { return ex.renew(record.Start.ID) }})
		slot.Release()
		slot = nil
		if err != nil {
			return ex.response, err
		}
		result := process.Result
		err = options.writeObserved(false, func(db store, observe func() (project.Observation, error)) error {
			observation, err := observe()
			captureDetail := captureFailureDetail(err)
			captureFailed := captureDetail != ""
			if err != nil && !captureFailed {
				return err
			}
			// An exhausted capture supplies no end tree. Preserve the child
			// outcome, but close the receipt without a counting pass.
			result.Tree = tree(observation)
			result.FinishedAt = db.now.Format(time.RFC3339Nano)
			current := db.current()
			if current != nil {
				var refused *holdwork.Refusal
				if !asHoldRefusal(current, &refused) {
					return current
				}
				process.StopError = current
			}
			if err := ex.keepFiles(db, record.Start, &result); err != nil {
				return err
			}
			result.Reasons = checkrecord.Qualification(record.Start.Tree, result.Tree, result.Outcome, current == nil, len(result.RefusedArtifacts) == 0)
			result.Counts = result.Outcome == "passed" && len(result.Reasons) == 0
			record.Result = &result
			ex.response.Checks = append(ex.response.Checks, summary(record))
			complete := captureFailed || index == len(ex.options.Names)-1 || process.StopError != nil || ctx.Err() != nil
			if complete {
				ex.response.Complete = true
				ex.response.NotStarted = append([]string{}, ex.options.Names[index+1:]...)
				ex.response.Failure = checkrecord.FailureFor(ex.response, captureDetail)
				if process.StopError != nil {
					var refused *holdwork.Refusal
					if asHoldRefusal(process.StopError, &refused) {
						ex.response.Failure = &checkrecord.Refusal{Code: refused.Code, TaskID: refused.TaskID, Message: refused.Message, Details: refused.Details}
					} else {
						return process.StopError
					}
				}
			}
			return ex.finish(db, record, complete)
		})
		if err != nil {
			return ex.response, err
		}
		if options.After != nil {
			if err := options.After(record); err != nil {
				return ex.response, err
			}
		}
		if ex.response.Complete || process.StopError != nil || ctx.Err() != nil {
			break
		}
	}
	return ex.response, responseError(ex.response)
}

func taskTarget(db store, task string) (*epicrecord.TaskTarget, error) {
	run, err := epicrun.CurrentForTask(db.conn, db.options.WorkspaceRoot, task)
	var unavailable *epicrun.UnavailableError
	if errors.As(err, &unavailable) {
		var state string
		if readErr := db.conn.QueryRow(`SELECT status FROM issues WHERE id=? AND kind='task'`, task).Scan(&state); readErr != nil {
			return nil, fmt.Errorf("read held task: %w", readErr)
		}
		return run.Target(), &holdwork.Refusal{Code: "transition-not-permitted", TaskID: task, Message: err.Error(), Details: map[string]any{"from_state": state, "to_state": "in_progress", "unsatisfied": []string{"epic-run-current"}}}
	}
	if err != nil || run == nil {
		return nil, err
	}
	return run.Target(), nil
}

func (ex *execution) validateTask(db store, paths []string) error {
	allowed := []string{}
	for name := range ex.policy.Effective.Checks {
		allowed = append(allowed, name)
	}
	slices.Sort(allowed)
	for _, name := range ex.options.Names {
		if _, ok := ex.policy.Effective.Checks[name]; !ok {
			return &checkrecord.Refusal{Code: "invalid-argument", Message: "unknown check: " + name, Details: map[string]any{"argument": "names", "value": name, "allowed": allowed}}
		}
	}
	var state string
	var lane sql.NullString
	if err := db.conn.QueryRow(`SELECT status,lane FROM issues WHERE id=? AND kind='task'`, ex.response.TaskID).Scan(&state, &lane); err != nil {
		return err
	}
	if state != "in_progress" {
		return &holdwork.Refusal{Code: "transition-not-permitted", TaskID: ex.response.TaskID, Message: "start the task before checking it", Details: map[string]any{"from_state": state, "to_state": "in_progress", "unsatisfied": []string{"task-in-progress"}}}
	}
	if !lane.Valid {
		return &holdwork.Refusal{Code: "lane-not-set", TaskID: ex.response.TaskID, Message: "the task has no lane", Details: map[string]any{"task_id": ex.response.TaskID}}
	}
	ex.response.Lane = lane.String
	if len(ex.options.Names) == 0 {
		floor, err := policy.ComputeFloor(ex.policy.Effective, paths)
		if err != nil {
			return err
		}
		ex.response.Lane = floor.Raise(ex.response.Lane)
		if ex.response.Lane != lane.String {
			ex.response.ChangedPathBytes = policy.PathBytes(paths)
		}
	}
	lane.String = ex.response.Lane
	if !ex.policy.Effective.Lanes[lane.String].ChecksSet {
		return &checkrecord.Refusal{Code: "checks-not-configured", TaskID: ex.response.TaskID, Message: "no checks set for " + lane.String + " in .fid.toml", Details: map[string]any{"lane": lane.String}, Next: "add checks to [lanes." + lane.String + "], then merge .fid.toml and git fetch"}
	}
	return nil
}

func (ex *execution) previous(db store, warn bool) error {
	records, err := checkread.Read(db.conn, ex.response.TaskID)
	if err != nil {
		return err
	}
	for _, record := range records {
		if record.Result != nil {
			continue
		}
		process := record.Start.Owner
		if record.Process != nil {
			process = *record.Process
		}
		alive, err := processAlive(process)
		if err != nil {
			return fmt.Errorf("inspect earlier check %s: %w", record.Start.ID, err)
		}
		if alive {
			return &checkrecord.Refusal{Code: "check-still-running", TaskID: ex.response.TaskID, Message: fmt.Sprintf("%s is still running from an earlier check (%s, pid %d)", record.Start.Name, record.Start.ID, process.PID), Details: map[string]any{"check_id": record.Start.ID, "pid": process.PID}, Next: fmt.Sprintf("wait for it to finish, or stop pid %d, then check again", process.PID)}
		}
		if warn && ex.options.Warning != nil {
			if err := ex.options.Warning("⚠ " + record.Start.ID + " never finished; its process has stopped"); err != nil {
				return err
			}
		}
	}
	return nil
}

func tree(observation project.Observation) checkrecord.Tree {
	return checkrecord.Tree{Head: observation.HeadOID, Tree: observation.TreeOID, Dirty: observation.Dirty, DirtyDigest: observation.DirtyDigest}
}

func (ex *execution) start(db store, name string, observe func() (project.Observation, error)) (checkrecord.Start, error) {
	id, err := db.newCheckID(journal.GenerateID)
	if err != nil {
		return checkrecord.Start{}, err
	}
	observation, err := observe()
	if err != nil {
		return checkrecord.Start{}, err
	}
	first := ex.requestID == ""
	if first {
		if err := policysnapshot.Ensure(db.lock, db.conn, ex.policy, db.now); err != nil {
			return checkrecord.Start{}, err
		}
	}
	owner, err := processIdentity(os.Getpid())
	if err != nil {
		return checkrecord.Start{}, err
	}
	check := ex.policy.Effective.Checks[name]
	definition := checkrecord.DefinitionFor(check)
	start := checkrecord.Start{Target: ex.response.Target, ChangedPathBytes: ex.response.ChangedPathBytes, ID: id, TaskID: ex.response.TaskID, HoldID: ex.options.HoldID, Actor: ex.options.Actor, Name: name, Definition: definition, DefinitionDigest: checkrecord.Digest(definition), EnvironmentDigest: checkrecord.Digest(ex.env), StartedAt: db.now.Format(time.RFC3339Nano), Tree: tree(observation), Owner: owner}
	if err := db.conn.QueryRow(`SELECT sequence FROM policy_snapshots WHERE digest=? ORDER BY sequence DESC LIMIT 1`, ex.policy.Effective.Digest()).Scan(&start.PolicySnapshot); err != nil {
		return start, err
	}
	effects := []journal.Effect{}
	if first {
		ex.requestID = id
		effects = append(effects, journal.Effect{Op: "insert", Table: "check_requests", PK: map[string]any{"id": id}, Values: map[string]any{"task_id": start.TaskID, "hold_id": start.HoldID, "actor": start.Actor, "names_json": encoded(ex.options.Names), "response_json": nil}})
	}
	effects = append(effects, journal.Effect{Op: "insert", Table: "check_starts", PK: map[string]any{"id": id}, Values: map[string]any{"request_id": ex.requestID, "task_id": start.TaskID, "name": name, "start_json": encoded(start)}})
	ex.response.CheckIDs = append(ex.response.CheckIDs, id)
	event, err := db.event("check.started", id, effects)
	if err != nil {
		return start, err
	}
	if first {
		_, err = journal.CommitIdempotent(db.lock, db.conn, ex.request, event, func(journal.Event) (journal.IdempotencyMutation, error) {
			return journal.IdempotencyMutation{EntityID: id, ResultJSON: encoded(ex.response)}, nil
		})
	} else {
		err = ex.commitProgress(db, event)
	}
	return start, err
}

func captureFailureDetail(err error) string {
	var refused *checkrecord.Refusal
	if errors.As(err, &refused) {
		return refused.RepositoryChangeDetail()
	}
	return ""
}

func responseError(response checkrecord.Response) error {
	if response.Failure != nil {
		return response.Failure
	}
	return nil
}
