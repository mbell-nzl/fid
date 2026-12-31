package holdwork

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// ReturnCIFailure accepts the person's or loop's observation without making
// a network call. The latest hand-off and current trusted policy are read
// under the same lock as the return.
func ReturnCIFailure(options Options, failure mergerecord.CIFailure) (Result, error) {
	return write(options, "rework.ci-failure", func(ctx writeContext) (journal.Event, map[string]any, error) {
		task := options.TaskID
		state, hold, err := journal.CIFailureTarget(ctx.conn, task, failure, ctx.now)
		refuse := func(reason string) (journal.Event, map[string]any, error) {
			return journal.Event{}, nil, &Refusal{Code: "transition-not-permitted", TaskID: task, Message: reason, Details: map[string]any{"from_state": state, "to_state": "in_progress", "unsatisfied": []string{reason}}}
		}
		var refused *journal.CIReturnRefusal
		if errors.As(err, &refused) {
			return refuse(refused.Reason)
		}
		if errors.Is(err, sql.ErrNoRows) && state == "" {
			return journal.Event{}, nil, &issues.NotFoundError{IssueID: task}
		}
		if err != nil {
			return journal.Event{}, nil, err
		}
		existing, err := mergerecord.ExistingCIReturn(ctx.conn, task, failure)
		if err != nil {
			return journal.Event{}, nil, err
		}
		if existing != "" {
			return journal.Event{}, map[string]any{"task_id": task, "returned": false, "id": existing}, nil
		}
		if state != "in_review" || hold == "" {
			return refuse("CI return requires the kept hand-off reservation in review")
		}
		loaded, err := policy.Load(options.WorkspaceRoot)
		if err != nil {
			return journal.Event{}, nil, err
		}
		id, err := journal.GenerateID("CFR", func(id string) (bool, error) {
			var n int
			err := ctx.conn.QueryRow(`SELECT count(*) FROM ci_rework_returns WHERE id=?`, id).Scan(&n)
			return n != 0, err
		})
		if err != nil {
			return journal.Event{}, nil, err
		}
		record := mergerecord.CIReturn{CIFailure: failure, ID: id, TaskID: task, Actor: options.Actor, At: holdsTimestamp(ctx.now), Policy: loaded.Effective, Source: loaded.Source}
		h, err := reviewrecord.LatestHandoff(ctx.conn, task)
		if err != nil {
			return journal.Event{}, nil, err
		}
		if err := journal.RequireLiveRunHandoff(ctx.conn, options.WorkspaceRoot, h); err != nil {
			return refuse(err.Error())
		}
		if err := record.Validate(h); err != nil {
			return refuse(err.Error())
		}
		effects, err := journal.CIReturnEffects(ctx.conn, hold, record, ctx.now)
		if err != nil {
			return journal.Event{}, nil, fmt.Errorf("return CI failure: %w", err)
		}
		event := journal.Event{EventType: "task.ci-failed", Aggregate: journal.Aggregate{ID: id, Type: "ci-rework"}, Effects: effects}
		return event, map[string]any{"task_id": task, "returned": true, "id": id}, nil
	})
}
