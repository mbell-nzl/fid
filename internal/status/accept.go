package status

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/workrecord"
)

func (result *Result) addUnaccepted(conn epicplan.Queryer, root string, view *epicrun.View) error {
	tasks, err := workrecord.NeedsAcceptance(conn, root)
	if err != nil {
		return err
	}
	var run *epicrun.Record
	if view != nil {
		approved := epicrun.Approved(view.Run, view.Reapprovals)
		run = &approved.Record
	}
	ids := make([]string, 0, len(tasks))
	for id, need := range tasks {
		repair, err := epicrun.ReadRepair(conn, id)
		if err != nil {
			return err
		}
		if repair != nil {
			continue
		}
		if run != nil {
			if view.State == "current" && run.Plan.Snapshot.Task(id) != nil {
				continue // The signed plan covers tasks and subtasks.
			}
			if run.ContainsTask(id) && len(need.Changes) == 0 {
				continue // Existing task membership covers initial acceptance.
			}
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		action := fmt.Sprintf("fid accept %s --actor human:<name>", id)
		need := tasks[id]
		summary := fmt.Sprintf("%s, created by %s, waits for you to accept it", id, need.Actor)
		if len(need.Changes) != 0 {
			summary = fmt.Sprintf("%s waits for you to accept it again. The changed criteria are %s.", id, strings.Join(need.Changes, ", "))
		}
		attempt, err := epicrecord.UnreconciledMergeAttempt(conn, id, "", "")
		if err != nil {
			return err
		}
		if attempt != "" {
			summary = strings.TrimSuffix(summary, ".") + ". Before cancelling, reconcile epic merge attempt " + attempt + "."
		} else {
			action += fmt.Sprintf(" or fid issue transition %s --to cancelled --actor human:<name> --reason <text> --idempotency-key <key>", id)
		}
		result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: "accept", Summary: summary, NextAction: &action, Subject: &Subject{Type: "issue", ID: id}})
	}
	return nil
}
