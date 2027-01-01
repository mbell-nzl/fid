package holdwork

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/reviewrecord"

	"github.com/mbell-nzl/fid/internal/handoffrecord"
)

// Observe the resulting hand-off when an earlier judge or CHANGES round
// might still bind to it. The recorded comparison supports judge reveal and
// review return admission without historical Git objects on rebuild/import.
// The hand-off record keeps the existing judge_binding field for this proof.
func (ctx writeContext) observeReviewBinding(h *handoffrecord.Record) error {
	var reviews int
	if err := ctx.conn.QueryRow(`SELECT count(*) FROM review_rounds WHERE task_id=?
		AND (json_extract(record_json,'$.stream')='judge' OR json_extract(record_json,'$.verdict')='CHANGES')`, h.TaskID).Scan(&reviews); err != nil {
		return fmt.Errorf("read hand-off reviews: %w", err)
	}
	if reviews == 0 {
		return nil
	}
	fp, err := reviewrecord.ReviewFingerprint(ctx.options.WorkspaceRoot, ctx.conn, h.TaskID, h.Base, h.Head)
	if err == nil {
		h.JudgeBinding = &fp
	}
	// An unavailable fingerprint still permits hand-off. The judge stays
	// sealed without proof, and next must observe the comparison for rework.
	return nil
}
