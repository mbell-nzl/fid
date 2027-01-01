package status

import (
	"fmt"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/policy"
)

// OpenEpicRun identifies the one open run for the loop, even when no
// task is currently selectable. The full signed plan remains on epic show.
type OpenEpicRun struct {
	ID         string          `json:"id"`
	EpicID     string          `json:"epic_id"`
	Branch     string          `json:"branch"`
	Base       policy.Source   `json:"base"`
	Repository string          `json:"repository"`
	State      string          `json:"state"`
	Changes    []string        `json:"changes,omitempty"`
	Repair     *epicrun.Repair `json:"repair,omitempty"`
}

func (r *Result) addEpicPlans(q epicplan.Queryer, root string, run *epicrun.View) error {
	rows, err := q.Query(`SELECT e.id,EXISTS(SELECT 1 FROM issues t WHERE t.parent_id=e.id AND t.kind='task' AND t.status='todo') FROM issues e WHERE e.kind='epic' AND e.status NOT IN ('done','cancelled') ORDER BY e.id`)
	if err != nil {
		return err
	}
	type pendingEpic struct {
		id        string
		unstarted bool
	}
	epics := []pendingEpic{}
	for rows.Next() {
		var epic pendingEpic
		if err := rows.Scan(&epic.id, &epic.unstarted); err != nil {
			_ = rows.Close()
			return err
		}
		epics = append(epics, epic)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	for _, epic := range epics {
		id := epic.id
		if run != nil && run.Run.EpicID == id {
			continue // This epic uses the separate run approval and landing path.
		}
		a, err := epicplan.Current(q, id, root)
		if err != nil {
			return err
		}
		if a.State == "stale" || epic.unstarted && a.State == "missing" {
			action := fmt.Sprintf(`fid epic approve %s --actor human:<name> --reason "<why>"`, id)
			summary := id + " plan approval is " + a.State
			if len(a.Changes) != 0 {
				summary += ". " + strings.Join(a.Changes, ". ")
			}
			r.NeedsYou = append(r.NeedsYou, NeedsYouItem{Kind: "epic-approval", Subject: &Subject{Type: "epic", ID: id}, Summary: summary, NextAction: &action})
		}
		eligible, err := epicrecord.ReadEligibility(q, id)
		if err != nil {
			return err
		}
		if !eligible.CanClose() {
			continue
		}
		views, err := epicplan.Views(q, id, root)
		if err != nil {
			return err
		}
		for _, v := range views {
			if v.State == "current" {
				continue
			}
			action := fmt.Sprintf(`fid epic validation pass %s %s --actor human:<name> --reason "<why>"`, id, v.ID)
			kind := "epic-validation-pass"
			if strings.HasPrefix(v.Verifier, "check:") {
				action = fmt.Sprintf("fid epic validation verify %s --actor <actor> --idempotency-key <key>", id)
				kind = "epic-validation-verify"
			}
			r.NeedsYou = append(r.NeedsYou, NeedsYouItem{Kind: kind, Subject: &Subject{Type: "epic", ID: id}, Summary: fmt.Sprintf("%s %s %s: %s", id, v.ID, v.Verifier, v.State), NextAction: &action})
		}
	}
	return nil
}

func (r *Result) addOpenEpicRun(q epicplan.Queryer, root string) (*epicrun.View, error) {
	open, err := epicrun.Open(q)
	if err != nil || open == nil {
		return nil, err
	}
	run, err := epicrun.Current(q, root, open.EpicID)
	if err != nil {
		return nil, err
	}
	if run != nil {
		r.EpicRun = &OpenEpicRun{ID: open.ID, EpicID: open.EpicID, Branch: open.Branch, Base: open.Base, Repository: open.Repository, State: run.State, Changes: run.Changes}
		r.EpicRun.Repair, err = epicrun.ActiveRepair(q, open.ID)
		if err != nil {
			return nil, err
		}
	}
	if run != nil && (run.State == "paused" || run.State == "disabled") {
		summary := open.EpicID + " pre-approval is " + run.State + ". " + strings.Join(run.Changes, ". ")
		command := "withdraw"
		var continuation error
		if run.State == "paused" {
			command = "pre-approve"
			plan, err := epicplan.Preview(q, open.EpicID)
			if err != nil {
				return nil, err
			}
			prior := epicrun.Approved(run.Run, run.Reapprovals)
			continuation = epicrun.ValidateContinuation(q, prior, plan, epicrun.CancelledTasks(plan))
			if continuation == nil {
				continuation = run.IdentityError
			}
		}
		item := NeedsYouItem{Kind: "epic-pre-approval", Subject: &Subject{Type: "epic", ID: open.EpicID}, Summary: summary}
		if continuation != nil {
			item.Summary += ". " + continuation.Error()
		} else {
			action := fmt.Sprintf(`fid epic %s %s --actor human:<name> --reason "<why>"`, command, open.EpicID)
			item.NextAction = &action
		}
		r.NeedsYou = append(r.NeedsYou, item)
	}
	return run, nil
}
