package doneeval

import (
	"fmt"
	"strings"

	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// ReviewFollowup describes an earlier CHANGES round on the current fingerprint.
// A new review is due only if the builder supplied fresh evidence for every
// open major before this hand-off. Otherwise the kept work must return to build.
type ReviewFollowup struct {
	RoundID string
	Review  *ReviewWork
}

// ReadReviewFollowup returns nil for ordinary review selection.
func ReadReviewFollowup(conn reviewrecord.Queryer, s Snapshot) (*ReviewFollowup, error) {
	if s.Task.State != "in_review" || s.Handoff == nil || s.Policy == nil || len(s.OpenMajors) == 0 {
		return nil, nil
	}
	// A missing primary round can still review the change and address the
	// finding, for example after a couriered separate CHANGES or a waiver.
	// Recovery is needed when the earlier CHANGES has occupied the gate.
	if due := DueReview(s); due != nil && due.Stream == "primary" {
		return nil, nil
	}
	// CHANGES can carry an earlier major without introducing a new finding.
	// Find the latest current CHANGES made while a still-open major existed.
	var changes *reviewrecord.RoundView
	openMajor := false
	for i := range s.Rounds {
		r := &s.Rounds[i]
		for _, f := range r.Findings {
			openMajor = openMajor || f.Open && f.Severity == "major"
		}
		if r.Current && r.Verdict == "CHANGES" && openMajor && r.HandoffID != s.Handoff.ID {
			changes = r
		}
	}
	if changes == nil {
		return nil, nil
	}
	result := &ReviewFollowup{RoundID: changes.ID}
	var prior string
	if err := conn.QueryRow(`SELECT id FROM handoffs WHERE task_id=? ORDER BY rowid DESC LIMIT 1 OFFSET 1`, s.Task.ID).Scan(&prior); err != nil {
		return nil, fmt.Errorf("read preceding hand-off: %w", err)
	}
	after, err := reviewrecord.AnswersAfterChanges(conn, s.Rounds)
	if err != nil {
		return nil, err
	}
	for _, r := range s.Rounds {
		for _, f := range r.Findings {
			if f.Open && f.Severity == "major" && !freshAnswer(f.Responses, after, prior, s.Handoff.ID, s.Handoff.Actor) {
				return result, nil
			}
		}
	}
	profiles, err := reviewrecord.RequiredProfiles(s.reviewHandoff(), *s.Policy)
	if err != nil {
		return nil, err
	}
	result.Review = reviewWork(s, changes.Stream, profiles)
	return result, nil
}

func freshAnswer(responses []reviewrecord.Response, after map[string]bool, prior, current, actor string) bool {
	older := map[string]bool{}
	for _, r := range responses {
		if !after[r.ID] || (r.HandoffID != prior && r.HandoffID != current) {
			older[strings.TrimSpace(r.Text)] = true
		}
	}
	for _, r := range responses {
		if r.HandoffID == prior && r.Actor == actor && !older[strings.TrimSpace(r.Text)] {
			return true
		}
	}
	return false
}
