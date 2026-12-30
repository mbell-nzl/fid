package epicwork

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicrun"
)

func (r *reportReader) reportLandingReviews(run *epicrun.View) error {
	evidence, err := readLandingReviews(r.conn, r.root, run)
	if err != nil {
		return err
	}
	for _, receipt := range evidence.Records {
		state := "stale"
		if receipt.Current {
			state = "current for observed head"
		} else if evidence.Binding == nil {
			state = "currency unavailable"
		}
		summary := fmt.Sprintf("%s · whole epic · %s · %s · %s · approval %s", receipt.ID, receipt.Kind, receipt.Binding.Head, state, receipt.Binding.ApprovalID)
		switch {
		case receipt.Sealed:
			r.add(reportReviews, "", "%s · sealed", summary)
		case receipt.Kind == epicreview.Rollback:
			r.add(reportReviews, "", "%s · %s · %s", summary, receipt.RecordedBy, receipt.Rollback)
		case receipt.Kind == epicreview.Judge:
			r.add(reportReviews, "", "%s · %s · %s · %s · %s: %s", summary, receipt.Review.Verdict, receipt.Review.Reason,
				receipt.Review.Reviewer.Actor, receipt.Answer.Actor, receipt.Answer.Decision)
		default:
			r.add(reportReviews, "", "%s · %s · %s · %s", summary, receipt.Review.Verdict, receipt.Review.Reviewer.Actor, unknown(receipt.Review.Reviewer.Model))
		}
	}
	return nil
}
