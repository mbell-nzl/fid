package epicwork

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/completionrecord"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/waiverrecord"
)

type taskReport struct {
	epicplan.Task
	handoff       *handoffrecord.Record
	completion    *completionrecord.Record
	frozen        *policy.Effective
	binding       fingerprint.Result
	effectiveLane string
}

func (r *reportReader) readTask(task epicplan.Task) error {
	t := taskReport{Task: task, effectiveLane: task.Lane}
	if err := r.readCompletion(&t); err != nil {
		return err
	}
	if err := r.readHandoff(&t); err != nil {
		return err
	}
	if err := r.readRules(t); err != nil {
		return err
	}
	if err := r.readWaivers(&t); err != nil {
		return err
	}
	if err := r.readChecks(t); err != nil {
		return err
	}
	if err := r.readCI(t); err != nil {
		return err
	}
	if err := r.readReviews(t); err != nil {
		return err
	}
	if err := r.readConflicts(t.ID); err != nil {
		return err
	}
	return r.readQuestions(t.ID)
}

func (r *reportReader) readCompletion(t *taskReport) error {
	if t.State != "done" {
		return nil
	}
	c, err := completionrecord.Read(r.conn, t.ID)
	if errors.Is(err, sql.ErrNoRows) {
		r.add(reportCI, t.ID, "completion receipt missing")
		return nil
	}
	if err != nil {
		return err
	}
	t.completion = &c
	return nil
}

func (r *reportReader) readHandoff(t *taskReport) error {
	h, err := handoffrecord.Latest(r.conn, t.ID)
	if errors.Is(err, sql.ErrNoRows) {
		if t.completion != nil {
			r.add(reportRules, t.ID, "completion hand-off %s missing", t.completion.HandoffID)
		}
		return nil
	}
	if err != nil {
		return err
	}
	t.handoff, t.effectiveLane = &h, h.Lane
	var raw string
	err = r.conn.QueryRow(`SELECT effective_json FROM policy_snapshots WHERE sequence=?`, h.PolicySnapshot).Scan(&raw)
	if err == nil {
		var p policy.Effective
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return err
		}
		t.frozen = &p
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if c := t.completion; c != nil {
		if c.HandoffID != h.ID {
			r.add(reportRules, t.ID, "completion hand-off %s differs from latest recorded hand-off", c.HandoffID)
		} else if c.Fingerprint.Fingerprint != "" {
			t.binding = fingerprint.Result{Algorithm: c.Fingerprint.Algorithm, Fingerprint: c.Fingerprint.Fingerprint, Base: c.Fingerprint.Base, Head: c.Fingerprint.Head}
		}
	}
	if t.binding.Fingerprint == "" && h.JudgeBinding != nil {
		t.binding = *h.JudgeBinding
	}
	if t.binding.Fingerprint == "" {
		// Older hand-offs predate recorded fingerprints. Their exact comparison
		// may still be available locally. A missing object remains a gap.
		fp, err := fingerprint.Compute(r.root, h.Base, h.Head)
		if err == nil {
			t.binding = fp
		}
	}
	return nil
}

func (r *reportReader) readWaivers(t *taskReport) error {
	waivers, err := waiverrecord.Read(r.conn, t.ID)
	if err != nil {
		return err
	}
	if len(waivers) == 0 {
		r.add(reportWaivers, t.ID, "waivers: none recorded")
	}
	for _, w := range waivers {
		state := "not known (fingerprint missing)"
		if t.binding.Fingerprint != "" {
			state = "stale"
			if w.Matches(t.binding) {
				state = "current for recorded hand-off"
				t.effectiveLane = w.Binding.Lane
			}
		}
		r.add(reportWaivers, t.ID, "%s · %s · %s · %s · lane %s · %s · %s", w.ID, state, w.Actor, w.At, w.Binding.Lane, w.Binding.Head, w.Reason)
	}
	return nil
}

func (t taskReport) reviewBindingState(algorithm, fp string) string {
	if t.binding.Fingerprint == "" {
		return "currency not known (fingerprint missing)"
	}
	if t.binding.Algorithm == algorithm && t.binding.Fingerprint == fp {
		return "current for recorded hand-off"
	}
	return "stale"
}

func (t taskReport) handoffDescription() string {
	if t.handoff == nil {
		return "no hand-off recorded"
	}
	return fmt.Sprintf("hand-off %s at %s", t.handoff.ID, t.handoff.Head)
}
