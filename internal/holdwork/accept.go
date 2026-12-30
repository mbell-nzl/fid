package holdwork

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/persondecision"
	"github.com/mbell-nzl/fid/internal/workrecord"
)

// Accept records a new decision when changed criteria lapse the previous
// acceptance. Repeating a current acceptance is harmless.
func Accept(options Options) (Result, error) {
	return write(options, "task.accept", func(ctx writeContext) (journal.Event, map[string]any, error) {
		var kind, category string
		if err := ctx.conn.QueryRow(`SELECT i.kind,s.category FROM issues i JOIN workflow_states s ON s.workflow_id=i.workflow_id AND s.state=i.status WHERE i.id=?`, options.TaskID).Scan(&kind, &category); err != nil {
			return journal.Event{}, nil, fmt.Errorf("accept requires an existing task or subtask: %w", err)
		}
		if (kind != "task" && kind != "subtask") || category == "completed" || category == "cancelled" {
			return journal.Event{}, nil, fmt.Errorf("accept requires an open task or subtask")
		}
		fields := map[string]any{"issue_id": options.TaskID, "accepted": true}
		id, err := currentAcceptance(ctx)
		if err != nil {
			return journal.Event{}, nil, err
		}
		if id != "" {
			fields["decision_id"] = id
			return journal.Event{}, fields, nil
		}
		reason := options.Reason
		if reason == "" {
			reason = "Accepted for work"
		}
		id, effect, err := persondecision.Effect(ctx.conn, "accept", options.Actor, kind, options.TaskID, reason, ctx.now)
		if err != nil {
			return journal.Event{}, nil, err
		}
		fields["decision_id"], fields["reason"] = id, reason
		return journal.Event{EventType: "work.accepted", Aggregate: journal.Aggregate{ID: options.TaskID, Type: "issue"}, Effects: []journal.Effect{effect}}, fields, nil
	})
}

func currentAcceptance(ctx writeContext) (string, error) {
	task := ctx.options.TaskID
	a, err := workrecord.SingleAcceptance(ctx.conn, task)
	if err != nil {
		return "", err
	}
	if len(a.Changes) != 0 {
		return workrecord.CurrentEpicAcceptance(ctx.conn, task, ctx.options.WorkspaceRoot)
	}
	if a.DecisionID != "" {
		return a.DecisionID, nil
	}
	var id string
	err = ctx.conn.QueryRow(`SELECT decision_id FROM epic_plan_acceptances WHERE issue_id=?`, task).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return id, err
}

// A lapsed acceptance needs a current person's decision before a reservation
// can be acquired or started. A current pre-approved run also covers its plan.
func (ctx writeContext) rejectLapsedAcceptance(task, from, to string) error {
	changes, err := workrecord.LapsedCriteria(ctx.conn, task, ctx.options.WorkspaceRoot)
	if err != nil || len(changes) == 0 {
		return err
	}
	run, err := epicrun.CurrentForTask(ctx.conn, ctx.options.WorkspaceRoot, task)
	if err == nil && run != nil {
		return nil
	}
	var unavailable *epicrun.UnavailableError
	if err != nil && !errors.As(err, &unavailable) {
		return err
	}
	return &Refusal{Code: "transition-not-permitted", TaskID: task, Message: task + " criteria changed since acceptance. Accept the task again", Details: map[string]any{"from_state": from, "to_state": to, "unsatisfied": []string{"task-accepted"}}}
}
