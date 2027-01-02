package epicwork

import (
	"fmt"
	"maps"
	"slices"

	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicrun"
)

func (r *reportReader) reportLandingReviews(run *epicrun.View) error {
	evidence, err := readLandingReviewsAt(r.conn, run, r.landing)
	if err != nil {
		return err
	}
	opinion := len(r.Sections)
	r.Sections = append(r.Sections, ReportSection{Heading: "REVIEWER OPINION", Facts: []ReportFact{}})
	for _, receipt := range evidence.Records {
		state := "stale"
		if receipt.Current {
			state = "current for observed landing binding"
		} else if evidence.Binding == nil {
			state = "currency unavailable"
		}
		summary := fmt.Sprintf("%s · whole epic · %s · %s · %s · approval %s", receipt.ID, receipt.Kind, receipt.Binding.Head, state, receipt.Binding.ApprovalID)
		if receipt.Landing != nil {
			summary += fmt.Sprintf(" · base %s · tree %s", receipt.Landing.Base, receipt.Landing.Tree)
		}
		switch {
		case receipt.Sealed:
			r.add(reportReviews, "", "%s · sealed", summary)
		case receipt.Kind == epicreview.Rollback:
			r.add(reportReviews, "", "%s · %s", summary, receipt.RecordedBy)
		case receipt.Kind == epicreview.Judge:
			r.add(reportReviews, "", "%s · %s · %s · %s · %s: %s", summary, receipt.Review.Verdict, receipt.Review.Reason,
				receipt.Review.Reviewer.Actor, receipt.Answer.Actor, receipt.Answer.Decision)
		default:
			r.add(reportReviews, "", "%s · %s · %s · %s", summary, receipt.Review.Verdict, receipt.Review.Reviewer.Actor, unknown(receipt.Review.Reviewer.Model))
			// A stale opinion still has open findings unless a verified
			// fix merge has addressed its return. The source finding and
			// resolution remain in the run's repair history.
			if fix := r.fixedReviews[receipt.ID]; fix != "" {
				r.add(reportReviews, fix, "%s · returned to verified landing fix %s", receipt.ID, fix)
			} else {
				for _, f := range receipt.Review.Findings {
					r.add(reportFindings, "", "%s · %s · %s", summary, f.Severity, f.Summary)
				}
			}
			if receipt.Current && receipt.Landing != nil {
				r.addReviewOpinion(opinion, receipt)
			}
		}
	}
	if len(r.Sections[opinion].Facts) == 0 {
		r.add(opinion, "", "No current whole-epic opinion recorded")
	}
	return nil
}

func (r *reportReader) addReviewOpinion(section int, receipt epicreview.View) {
	in := receipt.Review
	r.add(section, "", "%s · %s · %s · %s · %s · %s", receipt.ID, receipt.Kind, in.Reviewer.Actor, unknown(in.Reviewer.Model), in.Verdict, in.Purpose)
	r.add(section, "", "Verification · %s", in.Verification)
	if a := receipt.Assessment; a != nil {
		r.add(section, "", "Check effect · %s · %s", a.CheckEffect, a.CheckReason)
		r.add(section, "", "Rollback · %s", a.Rollback)
		for _, commit := range slices.Sorted(maps.Keys(a.Commits)) {
			r.add(section, "", "Commit %s · %s", commit, a.Commits[commit])
		}
		for _, id := range slices.Sorted(maps.Keys(a.LaterValidations)) {
			v := a.LaterValidations[id]
			state := "confirmed"
			if !v.Confirmed {
				state = "unconfirmed"
			}
			r.add(section, "", "%s later validation · %s · %s", id, state, v.Reason)
		}
	}
	for _, f := range in.Findings {
		location := ""
		if f.Location != nil {
			location = fmt.Sprintf(" · %s:%d", f.Location.File, f.Location.Line)
		}
		r.add(section, "", "%s · %s · %s%s · %s · %s", receipt.ID, f.Severity, f.Summary, location, f.Evidence, f.Fix)
	}
}
