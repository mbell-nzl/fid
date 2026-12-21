package holdwork

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
)

// Observe the resulting hand-off when there is a judge it might inherit. The
// return receipt describes the old comparison, so it cannot establish this
// one. Keeping this observation with the hand-off makes reveal independent of
// Git objects on rebuild/import, including first HOLD and observed-merge calls.
func (ctx writeContext) observeJudgeBinding(h *handoffrecord.Record) error {
	var judges int
	if err := ctx.conn.QueryRow(`SELECT count(*) FROM review_rounds WHERE task_id=?
		AND json_extract(record_json,'$.stream')='judge'`, h.TaskID).Scan(&judges); err != nil {
		return fmt.Errorf("read hand-off judges: %w", err)
	}
	if judges == 0 {
		return nil
	}
	fp, err := fingerprint.Compute(ctx.options.WorkspaceRoot, h.Base, h.Head)
	if err == nil {
		h.JudgeBinding = &fp
	}
	// An unavailable fingerprint still permits hand-off, as before. It supplies
	// no evidence for inherited reveal; the judge stays sealed without proof.
	return nil
}
