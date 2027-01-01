package holdwork

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/mbell-nzl/fid/internal/checkread"
	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/policysnapshot"
)

// Handoff records existing evidence and moves the task and its reservation in
// one Event. Only run work needs a PR target observation, made before the lock.
func Handoff(options Options) (Result, error) {
	if options.IdempotencyKey == "" {
		return Result{}, fmt.Errorf("handoff requires an idempotency key")
	}
	preview, observedErr := prepareHandoffObservation(options)
	return write(options, "task.handoff", func(ctx writeContext) (journal.Event, map[string]any, error) {
		hold, err := ctx.current()
		if err != nil {
			return journal.Event{}, nil, err
		}
		record, err := ctx.prepareHandoff(hold, preview, observedErr)
		if err != nil {
			return journal.Event{}, nil, err
		}
		if err := ctx.observeReviewBinding(&record); err != nil {
			return journal.Event{}, nil, err
		}
		raw, err := json.Marshal(record)
		if err != nil {
			return journal.Event{}, nil, err
		}
		var revision int
		if err := ctx.conn.QueryRow(`SELECT revision FROM issues WHERE id=?`, hold.TaskID).Scan(&revision); err != nil {
			return journal.Event{}, nil, err
		}
		change := map[string]any{"status": "in_review", "revision": revision + 1, "updated_at": record.At}
		if record.RaisedFrom != nil {
			change["lane"] = record.Lane
		}
		end := holds.End(hold.ID, "review", ctx.now)
		end.Values["kept"] = true
		effects := []journal.Effect{
			{Op: "insert", Table: "handoffs", PK: map[string]any{"id": record.ID}, Values: map[string]any{"task_id": hold.TaskID, "hold_id": hold.ID, "policy_snapshot": record.PolicySnapshot, "record_json": string(raw)}},
			{Op: "update", Table: "issues", PK: map[string]any{"id": hold.TaskID}, Values: change, Preconditions: map[string]any{"status": "in_progress", "revision": revision}},
			end,
		}
		return journal.Event{EventType: "task.handed-off", Aggregate: journal.Aggregate{ID: hold.TaskID, Type: "task"}, Effects: effects}, record.Fields(), nil
	})
}

func (ctx writeContext) prepareHandoff(hold holds.Hold, preview handoffObservation, observedErr error) (handoffrecord.Record, error) {
	var record handoffrecord.Record
	run, err := epicrun.CurrentForTask(ctx.conn, ctx.options.WorkspaceRoot, hold.TaskID)
	if err != nil {
		if run != nil {
			return record, handoffTargetRefusal(hold.TaskID, err.Error())
		}
		return record, err
	}
	currentRunID := ""
	if run != nil {
		currentRunID = run.ID
	}
	if expected := ctx.options.ExpectedRunID; expected != nil && *expected != currentRunID {
		return record, handoffTargetRefusal(hold.TaskID, "task target changed before hand-off; inspect fid status")
	}
	loaded, err := policy.Load(ctx.options.WorkspaceRoot)
	if err != nil {
		return record, err
	}
	var status string
	var lane sql.NullString
	if err := ctx.conn.QueryRow(`SELECT status,lane FROM issues WHERE id=? AND kind='task'`, hold.TaskID).Scan(&status, &lane); err != nil {
		return record, err
	}
	if status != "in_progress" {
		return record, &Refusal{Code: "transition-not-permitted", TaskID: hold.TaskID, Message: hold.TaskID + " must be started before hand-off", Details: map[string]any{"from_state": status, "to_state": "in_review", "unsatisfied": []string{"task-in-progress"}}}
	}
	if !lane.Valid {
		return record, &Refusal{Code: "lane-not-set", TaskID: hold.TaskID, Message: hold.TaskID + " has no lane", Details: map[string]any{"task_id": hold.TaskID}}
	}
	if !loaded.Effective.TestAdequacySet {
		return record, &checkrecord.Refusal{Code: "test-paths-not-configured", TaskID: hold.TaskID, Message: "no test paths set in .fid.toml", Details: map[string]any{}, Next: "add [review] test_adequacy, then merge .fid.toml and git fetch"}
	}
	if observedErr != nil {
		return record, observedErr
	}
	if err := preview.requireTarget(hold.TaskID, run); err != nil {
		return record, err
	}
	observation, err := preview.project.Recheck(ctx.options.WorkspaceRoot)
	if err != nil {
		return record, err
	}
	if preview.pr != nil && preview.pr.HeadSHA != observation.HeadOID {
		return record, handoffTargetRefusal(hold.TaskID, "PR head differs from the work being handed off to "+run.Branch)
	}
	if observation.Dirty {
		return record, &checkrecord.Refusal{Code: "tree-dirty", TaskID: hold.TaskID, Message: hold.TaskID + " has uncommitted changes; commit them before hand-off", Details: map[string]any{"worktree": ctx.options.WorkspaceRoot}}
	}
	var repair *epicrun.Repair
	if run != nil {
		repair, err = epicrun.ReadRepair(ctx.conn, hold.TaskID)
		if err != nil {
			return record, err
		}
	}
	comparison, edited, err := epicrun.CompareTask(ctx.options.WorkspaceRoot, hold.TaskID, preview.target, repair)
	if err != nil {
		return record, err
	}
	if preview.pr != nil && preview.pr.BaseSHA != comparison.Tip {
		return record, handoffTargetRefusal(hold.TaskID, "PR base differs from "+comparison.Ref+"; fetch the epic branch and retry hand-off")
	}
	if comparison.Head != observation.HeadOID {
		return record, fmt.Errorf("repository changed during hand-off")
	}
	if err := epicrun.ValidateRepairEvidence(repair, edited, comparison.Paths, observation.TreeOID); err != nil {
		return record, err
	}
	floor, err := policy.ComputeFloor(loaded.Effective, comparison.Paths)
	if err != nil {
		return record, err
	}
	effectiveLane := floor.Raise(lane.String)
	required, err := policy.Required(loaded.Effective, effectiveLane, hold.TaskID, comparison.Paths)
	if err != nil {
		return record, err
	}
	records, err := checkread.Read(ctx.conn, hold.TaskID)
	if err != nil {
		return record, err
	}
	evaluation := checkread.EvaluateTarget(hold.TaskID, observation.TreeOID, preview.target, required, loaded.Effective.Checks, records)
	if refusal := evaluation.Refusal(hold.TaskID); refusal != nil {
		refusal.Next = "fid check --hold " + hold.ID + " --actor " + ctx.options.Actor + " --idempotency-key <key>"
		return record, refusal
	}
	problems, err := checkread.VerifyKept(ctx.options.WorkspaceRoot, evaluation)
	if err != nil {
		return record, err
	}
	if len(problems) != 0 {
		ids := []string{}
		for _, problem := range problems {
			ids = append(ids, problem.ArtifactID)
		}
		return record, &checkrecord.Refusal{Code: "kept-artifact-unavailable", TaskID: hold.TaskID, Message: "kept Artifacts are missing or changed; restore them or check again before hand-off", Details: map[string]any{"artifact_ids": ids}, Next: "fid check --hold " + hold.ID + " --actor " + ctx.options.Actor + " --idempotency-key <key>"}
	}
	id, err := journal.GenerateID("HOF", func(candidate string) (bool, error) {
		var found int
		err := ctx.conn.QueryRow(`SELECT 1 FROM handoffs WHERE id=?`, candidate).Scan(&found)
		if err == sql.ErrNoRows {
			return false, nil
		}
		return err == nil, err
	})
	if err != nil {
		return record, err
	}
	if err := policysnapshot.Ensure(ctx.lock, ctx.conn, loaded, ctx.now); err != nil {
		return record, err
	}
	if err := ctx.conn.QueryRow(`SELECT sequence FROM policy_snapshots ORDER BY sequence DESC LIMIT 1`).Scan(&record.PolicySnapshot); err != nil {
		return record, err
	}
	record.View = handoffrecord.View{Target: preview.target, ID: id, PR: ctx.options.PR, Head: observation.HeadOID, Base: comparison.Base, RequiredChecks: required, ResultIDs: []string{}, At: holds.Timestamp(ctx.now)}
	record.TaskID, record.HoldID, record.Actor, record.Tree, record.Lane = hold.TaskID, hold.ID, ctx.options.Actor, observation.TreeOID, effectiveLane
	record.Floor = &floor
	if effectiveLane != lane.String {
		record.RaisedFrom = &lane.String
	}
	record.DefinitionDigests = map[string]string{}
	record.SetPaths(comparison.Paths)
	if repair != nil {
		record.RepairPathBytes = policy.PathBytes(edited)
	}
	for _, name := range required {
		record.DefinitionDigests[name] = checkrecord.Digest(checkrecord.DefinitionFor(loaded.Effective.Checks[name]))
		record.ResultIDs = append(record.ResultIDs, evaluation.LatestResultIDs[name])
	}
	return record, nil
}
