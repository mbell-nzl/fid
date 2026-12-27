package show

import (
	"github.com/mbell-nzl/fid/internal/mergeready"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func (result *Result) readMergeReadiness(root string) error {
	if result.Issue.Kind != "task" || result.Issue.Status != "in_review" || result.Handoff == nil || result.Merge != nil {
		return nil
	}
	conn, err := reviewwork.OpenProjection(root)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	tx, err := conn.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	result.MergeReadiness, err = mergeready.ReadForDisplay(root, tx, result.Issue.ID)
	return err
}
