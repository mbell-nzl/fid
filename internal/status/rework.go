package status

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func (result *Result) addReworkLimit(conn reviewrecord.Queryer, task string, r *doneeval.ReworkLimit) error {
	if r == nil {
		var err error
		r, err = doneeval.ReadReworkLimit(conn, task)
		if err != nil {
			return err
		}
	}
	if r == nil || !r.Reached() {
		return nil
	}
	summary := fmt.Sprintf("%s reached its rework cap (%d rounds asked for changes; cap %d)", task, r.Count, r.Cap)
	if r.CIFailures > 0 {
		summary = fmt.Sprintf("%s reached its rework cap (rework count %d, %d from CI, cap %d)", task, r.Count, r.CIFailures, r.Cap)
	}
	action := fmt.Sprintf("fid rework allow %s --rounds <n> --actor human:<name> --reason <text> or fid takeover %s --actor human:<name> --reason <text> or fid issue transition %s --to cancelled --actor human:<name> --reason <text>", task, task, task)
	result.NeedsYou = append(result.NeedsYou, NeedsYouItem{Kind: "rework-cap", Summary: summary, NextAction: &action, Subject: &Subject{Type: "task", ID: task}})
	return nil
}
