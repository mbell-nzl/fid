package show

import (
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/status"
)

func (text textWriter) epicMerge(r Result) []string {
	receipt := r.EpicMerge
	if receipt == nil {
		return nil
	}
	details := "Attempt " + receipt.Attempt.ID + " under pre-approval " + receipt.Attempt.Permit.ApprovalID + " by " + receipt.Attempt.Permit.Actor + " · " + receipt.Summary()
	return text.value("Epic merge", details)
}

// A counted task merge has its own historical set of counting passes, even
// when show is run from another task's checkout or an imported ledger.
func (result *Result) epicMergeChecks() {
	permit := result.EpicMerge.Attempt.Permit
	result.ChecksBase = &permit.Request.Base
	if result.Handoff != nil {
		result.Floor = result.Handoff.Floor
	}
	for _, id := range permit.CheckIDs {
		found := false
		for _, record := range result.IssueView.Checks {
			if record.Start.ID != id {
				continue
			}
			found = true
			result.Checks = append(result.Checks, Check{Name: record.Start.Name, Start: &record.Start, Process: record.Process, Result: record.Result, Required: boolPointer(true), Satisfied: boolPointer(record.Result != nil && record.Result.Counts && record.Result.Outcome == "passed")})
			break
		}
		if !found {
			result.Warnings = append(result.Warnings, status.NewWarning("epic-merge-check-missing", "Recorded epic merge check missing: "+id, "fid rebuild", map[string]any{"check_id": id}))
		}
	}
	slices.SortStableFunc(result.Checks, func(a, b Check) int { return strings.Compare(a.Name, b.Name) })
}
