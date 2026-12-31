package epicwork

import (
	"fmt"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
)

func (r *reportReader) reportUpdates(run string) error {
	repairs, err := epicrun.Repairs(r.conn, run)
	if err != nil {
		return err
	}
	for _, repair := range repairs {
		task := epicplan.Task{ID: repair.RepairID, Kind: "task", Lane: "assured", Title: epicrun.RepairTitle}
		if err := r.conn.QueryRow(`SELECT status FROM issues WHERE id=?`, task.ID).Scan(&task.State); err != nil {
			return err
		}
		r.add(reportConflicts, task.ID, "run repair · main %s into %s · %s", repair.Main.Commit, repair.Base, repair.Reason)
		for _, path := range repair.Conflicts {
			r.add(reportConflicts, task.ID, "conflicting path %q", path)
		}
		if err := r.readTask(task); err != nil {
			return err
		}
		receipt, err := epicmerge.TaskReceipt(r.conn, task.ID)
		if err != nil {
			return err
		}
		if receipt == nil {
			r.add(reportCI, task.ID, "repair awaits a verified update merge · green source main CI at %s", repair.Main.Commit)
		}
	}
	receipts, err := epicmerge.RunReceipts(r.conn, run)
	if err != nil {
		return err
	}
	for _, receipt := range receipts {
		p := receipt.Attempt.Permit
		if p.Update == nil {
			continue
		}
		kind := "clean update (Git's merge tree)"
		if p.Update.RepairID != "" {
			kind = "reviewed update repair"
		}
		r.add(reportConflicts, p.TaskID, "%s · main %s into %s · %s · %s · %s", kind, p.Update.Main.Commit, p.Request.Base, p.Request.PR, receipt.Attempt.ID, receipt.Summary())
		r.add(reportCI, p.TaskID, "%s · green main push CI at %s · PR tested tree %s · run %d attempt %d", kind, p.Default.Commit, p.CI.Tree, p.CI.RunID, p.CI.Attempt)
		if p.Update.Main != p.Default {
			r.add(reportCI, p.TaskID, "green pinned main push CI at %s", p.Update.Main.Commit)
		}
		if p.Update.RepairID != "" {
			r.add(reportConflicts, p.TaskID, "repair paths: %s · resolution: %s", fmt.Sprint(p.RepairPaths), strings.TrimSpace(p.RepairResolution))
			r.add(reportReviews, p.TaskID, "update review receipts %s", strings.Join(p.ReviewIDs, ", "))
		}
	}
	return nil
}
