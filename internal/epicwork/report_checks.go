package epicwork

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/checkread"
	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/policy"
)

// Epic validation receipts are immutable, even when a subsequent attempt
// supersedes a result or the validation itself is edited or removed.
func (r *reportReader) readEpicChecks(views []epicplan.View) error {
	active := make(map[string]epicplan.View, len(views))
	for _, v := range views {
		active[v.ID] = v
	}
	rows, err := r.conn.Query(`SELECT e.record_json,coalesce(c.verifier,'')
FROM epic_validation_results e LEFT JOIN epic_validation_changes c
 ON c.epic_id=e.epic_id AND c.ordinal=e.ordinal AND c.generation=e.generation
WHERE e.epic_id=? ORDER BY e.rowid`, r.EpicID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw, verifier string
		var p epicplan.Pass
		if err := rows.Scan(&raw, &verifier); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return err
		}
		if p.Check == nil && !strings.HasPrefix(verifier, "check:") {
			continue
		}
		text := fmt.Sprintf("%s · revision %d · %s · %s · %s · %s", p.ValidationID, p.Generation, unknown(verifier), p.ID, p.Commit, p.Outcome)
		if p.Check == nil {
			text += " · check result missing"
		} else {
			text += fmt.Sprintf(" · receipt counts: %t", p.Check.Counts)
			if p.Check.Outcome != p.Outcome {
				text += " · check outcome: " + p.Check.Outcome
			}
			if p.Check.Tree.Head != p.Commit {
				text += " · finished at " + p.Check.Tree.Head
			}
			if len(p.Check.Reasons) > 0 {
				text += " · " + strings.Join(p.Check.Reasons, ", ")
			}
		}
		if view, ok := active[p.ValidationID]; !ok {
			text += " · validation no longer active"
		} else if view.Generation != p.Generation {
			text += fmt.Sprintf(" · previous revision (active revision %d)", view.Generation)
		} else if p.Landing != nil {
			state := "stale"
			if view.Pass != nil && view.Pass.ID == p.ID {
				state = view.State
			}
			text += " · whole epic · " + state
		}
		r.add(reportChecks, "", "%s · %s", text, unknown(p.Actor))
	}
	return rows.Err()
}

func (r *reportReader) readChecks(t taskReport) error {
	records, err := checkread.Read(r.conn, t.ID)
	if err != nil {
		return err
	}
	finished := map[string]bool{}
	for _, c := range records {
		text := fmt.Sprintf("%s · %s · %s", c.Start.Name, c.Start.ID, c.Start.Tree.Head)
		if c.Result == nil {
			text += " · result missing (unfinished)"
		} else {
			finished[c.Start.ID] = true
			text += fmt.Sprintf(" · %s · receipt counts: %t", c.Result.Outcome, c.Result.Counts)
			if c.Result.Tree.Head != "" && c.Result.Tree.Head != c.Start.Tree.Head {
				text += " · finished at " + c.Result.Tree.Head
			}
			if len(c.Result.Reasons) > 0 {
				text += " · " + strings.Join(c.Result.Reasons, ", ")
			}
		}
		r.add(reportChecks, t.ID, "%s", text)
	}
	if t.handoff == nil {
		r.add(reportChecks, t.ID, "check evidence missing (no hand-off recorded)")
		return nil
	}
	h := t.handoff
	for i, id := range h.ResultIDs {
		if !finished[id] {
			name := "check"
			if i < len(h.RequiredChecks) {
				name = h.RequiredChecks[i]
			}
			r.add(reportChecks, t.ID, "%s · hand-off check receipt %s missing for %s", name, id, h.Head)
		}
	}
	if t.effectiveLane != h.Lane {
		if err := r.readWaivedChecks(t, records); err != nil {
			return err
		}
	}
	if t.frozen == nil || !t.frozen.Lanes[h.Lane].ChecksSet || h.RequiredChecks == nil {
		r.add(reportChecks, t.ID, "required check evidence missing for %s (hand-off requirements unavailable)", h.Head)
		return nil
	}
	if len(h.RequiredChecks) == 0 {
		r.add(reportChecks, t.ID, "No checks required by recorded hand-off at %s", h.Head)
	}
	// A later attempt may be a fact worth showing without changing the
	// historical hand-off. For completed work use only the receipts named
	// at its hand-off when describing gaps in that hand-off's checks.
	if t.State == "done" {
		bound := []checkrecord.Record{}
		for _, c := range records {
			if slices.Contains(h.ResultIDs, c.Start.ID) {
				bound = append(bound, c)
			}
		}
		records = bound
	}
	evaluation := checkread.EvaluateTarget(t.ID, h.Tree, h.Target, h.RequiredChecks, t.frozen.Checks, records)
	for _, name := range evaluation.Missing {
		r.add(reportChecks, t.ID, "%s · counting pass missing for hand-off at %s", name, h.Head)
	}
	return nil
}

func (r *reportReader) readWaivedChecks(t taskReport, records []checkrecord.Record) error {
	h := t.handoff
	if t.frozen == nil || h.ChangedPaths == nil {
		r.add(reportChecks, t.ID, "effective lane %s check requirements missing for %s (hand-off policy or paths missing)", t.effectiveLane, h.Head)
		return nil
	}
	required, err := policy.Required(*t.frozen, t.effectiveLane, t.ID, h.Paths())
	if err != nil {
		r.add(reportChecks, t.ID, "effective lane %s check requirements missing for %s: %s", t.effectiveLane, h.Head, err)
		return nil
	}
	// A waiver can require checks outside the historical hand-off's list.
	// For completed tasks, use the receipts available to done. Later attempts
	// remain visible in the check history above.
	if t.State == "done" {
		if t.completion == nil {
			r.add(reportChecks, t.ID, "effective lane %s check evidence missing (completion receipt missing)", t.effectiveLane)
			return nil
		}
		records, err = journal.ChecksBeforeCompletion(r.root, t.completion.ID, records)
		if err != nil {
			return err
		}
	}
	evaluation := checkread.EvaluateTarget(t.ID, h.Tree, h.Target, required, t.frozen.Checks, records)
	for _, name := range evaluation.Missing {
		r.add(reportChecks, t.ID, "%s · counting pass missing for effective lane %s at hand-off %s", name, t.effectiveLane, h.Head)
	}
	return nil
}

func (r *reportReader) readCI(t taskReport) error {
	prCurrent, current, err := r.readEpicTaskCI(t)
	if err != nil {
		return err
	}
	if t.handoff != nil && !prCurrent {
		r.add(reportCI, t.ID, "PR-head CI evidence missing for %s (the ledger records merge CI)", t.handoff.Head)
	}
	// Preserve historical observations as well as the latest, including
	// attempts which were superseded or were made on another recorded commit.
	rows, err := r.conn.Query(`SELECT record_json FROM merge_observations WHERE task_id=? ORDER BY rowid`, t.ID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	completionMerge := false
	for rows.Next() {
		var raw string
		var merge mergerecord.Merge
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &merge); err != nil {
			return err
		}
		current = current || t.handoff != nil && merge.HandoffID == t.handoff.ID
		completionMerge = completionMerge || t.completion != nil && merge.ID == t.completion.MergeID
		if err := r.readMergeCI(t, merge); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if t.completion != nil && !completionMerge {
		r.add(reportCI, t.ID, "completion merge receipt %s missing", t.completion.MergeID)
	}
	if t.handoff == nil {
		r.add(reportCI, t.ID, "CI evidence missing (no hand-off recorded)")
	} else if !current {
		r.add(reportCI, t.ID, "CI evidence missing for %s (no matching merge observation)", t.handoffDescription())
	}
	return nil
}

// A task counted in a run already has exact-head PR CI and a verified merge
// observation in its epic receipt. Ordinary CI observations remain historical.
func (r *reportReader) readEpicTaskCI(t taskReport) (prCurrent, mergeCurrent bool, err error) {
	receipt, err := epicmerge.TaskReceipt(r.conn, t.ID)
	if err != nil || receipt == nil {
		return false, false, err
	}
	p := receipt.Attempt.Permit
	prCurrent = t.handoff != nil && p.Request.HandoffID == t.handoff.ID && p.Request.Head == t.handoff.Head
	mergeCurrent = prCurrent && receipt.Observation != nil && receipt.Observation.InEpic
	state := "historical hand-off"
	if prCurrent {
		state = "current for recorded hand-off"
	}
	r.add(reportCI, t.ID, "epic task %s · %s · under pre-approval %s · %s · PR head %s · PR tested tree %s · run %d attempt %d · %s",
		receipt.Summary(), p.Request.Target.Branch, p.ApprovalID, receipt.Attempt.ID, p.Request.Head, p.CI.Tree, p.CI.RunID, p.CI.Attempt, state)
	return prCurrent, mergeCurrent, nil
}

func (r *reportReader) readMergeCI(t taskReport, m mergerecord.Merge) error {
	task := t.ID
	r.add(reportCI, task, "merge %s · %s · %s · hand-off %s", m.MergeCommit, m.BaseBranch, m.PR, m.HandoffID)
	results, err := mergerecord.CIResults(r.conn, task, m.ID)
	if err != nil {
		return err
	}
	ids := map[string]bool{}
	runs := make([]github.WorkflowRun, 0, len(results))
	for _, c := range results {
		ids[c.ID] = true
		runs = append(runs, github.WorkflowRun{ID: c.RunID, Attempt: c.Attempt, WorkflowID: c.WorkflowID, Name: c.Name, Path: c.Path, Event: c.Event, HeadSHA: c.HeadSHA, Status: c.Status, Conclusion: c.Conclusion, URL: c.URL})
	}
	evaluated := github.EvaluateCI(m.MergeCommit, runs)
	for i, run := range evaluated.Runs {
		text := fmt.Sprintf("%s · %s · run %d attempt %d · %s · %s", run.HeadSHA, run.Name, run.ID, run.Attempt, run.Conclusion, results[i].ID)
		if run.Ignored != "" {
			text += " · ignored: " + string(run.Ignored)
		}
		r.add(reportCI, task, "%s", text)
	}
	if c := t.completion; c != nil && c.MergeID == m.ID {
		for _, id := range append(slices.Clone(c.CIResultIDs), c.ObservedCIResultIDs...) {
			if !ids[id] {
				r.add(reportCI, task, "completion CI receipt missing: %s · merge %s", id, m.MergeCommit)
				ids[id] = true // list each missing receipt once
			}
		}
	}
	if evaluated.Verdict == github.Waiting {
		r.add(reportCI, task, "CI evidence missing on merge %s", m.MergeCommit)
	}
	return nil
}
