package status

import (
	"fmt"
	"sort"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/workrecord"
)

func (result *Result) addUnaccepted(conn epicplan.Queryer, root string) error {
	tasks, err := workrecord.Unaccepted(conn, root)
	if err != nil {
		return err
	}
	run, err := epicrun.Open(conn)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(tasks))
	for id := range tasks {
		if run != nil && run.Plan.Snapshot != nil && run.Plan.Snapshot.Task(id) != nil {
			continue // The person already read this plan when pre-approving the run.
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		action := fmt.Sprintf("fid accept %s --actor human:<name> or fid issue transition %s --to cancelled --actor human:<name> --reason <text> --idempotency-key <key>", id, id)
		result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: "accept", Summary: fmt.Sprintf("%s, created by %s, waits for you to accept it", id, tasks[id]), NextAction: &action, Subject: &Subject{Type: "issue", ID: id}})
	}
	return nil
}
