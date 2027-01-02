package epicwork

import (
	"fmt"
	"strings"

	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicrun"
)

func (r *reportReader) reportLandingEvidence(run *epicrun.View) error {
	var binding *epicrecord.LandingBinding
	if run.State == "current" {
		b, err := epiclanding.Binding(r.conn, r.root, epicrun.Approved(run.Run, run.Reapprovals))
		if err == nil {
			binding = &b
		}
	}
	if binding != nil && binding.Base != r.policyCommit {
		return fmt.Errorf("landing binding changed while reading decision page")
	}
	r.landing = binding
	e, err := epiclanding.Read(r.conn, r.root, run.Run.ID, binding)
	if err != nil {
		return err
	}
	for _, v := range e.Records {
		state := "stale"
		if binding == nil {
			state = "currency unavailable"
		} else if v.Current {
			state = "current for observed head"
		}
		if c := v.Check; c != nil {
			r.add(reportChecks, "", "whole epic · %s · %s · %s · %s · receipt counts: %t · %s", c.Name, v.ID, v.Binding.Head, c.Result.Outcome, c.Result.Counts, state)
		} else if ci := v.CI; ci != nil {
			r.add(reportCI, "", "whole epic · %s · %s · %s · run %d attempt %d · tested tree %s · %s", v.ID, v.Binding.Head, ci.PR, ci.Result.RunID, ci.Result.Attempt, ci.Result.Tree, state)
		}
	}
	if binding == nil {
		if len(e.Records) != 0 {
			r.add(reportChecks, "", "whole-epic landing evidence needs a current approval, completed epic branch and fetched tips")
		}
		return nil
	}
	r.add(reportChecks, "", "Whole-epic decision page · approval %s · head %s · base %s · tree %s", binding.ApprovalID, binding.Head, binding.Base, binding.Tree)
	switch e.WholeReview.Next {
	case "complete":
		r.add(reportReviews, "", "whole-epic review evidence complete for %s", binding.Head)
	case "changes":
		r.add(reportReviews, "", "whole-epic review requests changes for %s", binding.Head)
	default:
		r.add(reportReviews, "", "whole-epic review evidence needed for %s · %s", binding.Head, e.WholeReview.Next)
	}
	present := map[string]bool{}
	for _, receipt := range e.WholeReview.Records {
		present[receipt.Kind] = true
	}
	var missing []string
	for _, kind := range []string{epicreview.Primary, epicreview.Rollback, epicreview.Separate, epicreview.Judge} {
		if !present[kind] {
			missing = append(missing, kind)
		}
	}
	if len(missing) != 0 {
		r.add(reportReviews, "", "whole-epic receipts missing · %s", strings.Join(missing, ", "))
	}
	for _, v := range e.MissingValidations {
		r.add(reportValidations, "", "whole epic · %s · %s pass needed for %s · %s", v.ID, v.Verifier, binding.Head, v.State)
	}
	if len(e.MissingChecks) > 0 {
		r.add(reportChecks, "", "whole epic · counting passes needed for %s · %s", binding.Head, strings.Join(e.MissingChecks, ", "))
	}
	if !e.CICurrent {
		r.add(reportCI, "", "whole epic · draft CI evidence needed for %s", binding.Head)
	}
	return nil
}
