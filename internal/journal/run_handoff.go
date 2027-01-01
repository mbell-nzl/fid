package journal

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// RequireLiveRunHandoff checks the live plan, including its default-branch
// documents and policy. Writers call it under the ledger lock, after
// identifying the exact current hand-off.
func RequireLiveRunHandoff(q reviewrecord.Queryer, root string, h handoffrecord.Record) error {
	run, err := epicrun.CurrentForTask(q, root, h.TaskID)
	if err != nil {
		return err
	}
	if run == nil && h.Target == nil {
		return nil
	}
	if run != nil && run.Target().Equal(h.Target) {
		owns, err := run.OwnsTask(q, h.TaskID)
		if err != nil {
			return err
		}
		if owns {
			return nil
		}
	}
	return fmt.Errorf("hand-off %s does not target the current epic run", h.ID)
}

// requireRecordedRunHandoff is the replayable part of the gate. A returned
// hand-off remains bound to its own run even when a later run has the same
// branch and base. A current HOLD stops further work on that hand-off.
func requireRecordedRunHandoff(q reviewrecord.Queryer, h handoffrecord.Record) error {
	run, err := epicrun.ValidateTaskTarget(q, h.TaskID, h.Target)
	if err != nil || run == nil {
		return err
	}
	return requireNoRunJudgeHold(q, h)
}

func requireNoRunJudgeHold(q reviewrecord.Queryer, h handoffrecord.Record) error {
	rounds, err := reviewrecord.Read(q, h.TaskID)
	if err != nil {
		return err
	}
	var binding reviewrecord.Binding
	if h.JudgeBinding != nil {
		binding = reviewrecord.Bind(*h.JudgeBinding)
	}
	for _, r := range rounds {
		if r.Stream != "judge" || r.Verdict != "HOLD" {
			continue
		}
		current, err := reviewrecord.JudgeCurrent(q, r, h, binding)
		if err != nil {
			return err
		}
		if current {
			return fmt.Errorf("epic task %s: judge HOLD: %s", h.TaskID, r.Reason)
		}
	}
	return nil
}
