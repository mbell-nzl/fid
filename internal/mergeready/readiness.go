// Package mergeready evaluates the ledger conditions for a delegated merge.
// It does not inspect GitHub or fetch; the loop checks PR head and CI itself.
package mergeready

import (
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

type Result struct {
	Ready                bool     `json:"ready"`
	Head                 string   `json:"head"`
	Missing              []string `json:"missing"`
	RequiredGitHubChecks []string `json:"required_github_checks"`
}

type snapshot struct {
	reviews          doneeval.Snapshot
	reviewsAvailable bool
	policy           *policy.Effective
	defaultCommit    string
	judge            *reviewrecord.Round
	held             bool
}

func evaluate(s snapshot) Result {
	h := s.reviews.Handoff
	r := Result{Head: h.Head, Missing: []string{}, RequiredGitHubChecks: []string{}}
	assured := s.reviews.Task.Lane == "assured" || h.Lane == "assured"
	if assured {
		r.Missing = append(r.Missing, "assured-lane")
	}
	if s.policy == nil {
		r.Missing = append(r.Missing, "policy-unavailable")
	} else {
		r.RequiredGitHubChecks = append(r.RequiredGitHubChecks, s.policy.RequiredGitHubChecks...)
		if !assured && !s.policy.Lanes[s.reviews.Task.Lane].AutoMerge {
			r.Missing = append(r.Missing, "auto-merge-disabled")
		}
		if len(r.RequiredGitHubChecks) == 0 {
			r.Missing = append(r.Missing, "github-checks-not-configured")
		}
	}
	if !s.reviewsAvailable || !doneeval.ReviewsDone(s.reviews) {
		r.Missing = append(r.Missing, "reviews-not-approved")
	}
	if s.judge == nil || s.judge.HandoffID != h.ID || s.judge.Verdict != "MERGE" {
		r.Missing = append(r.Missing, "judge-not-merge")
	}
	if s.held {
		r.Missing = append(r.Missing, "merge-held")
	}
	if s.defaultCommit == "" || h.Base != s.defaultCommit {
		r.Missing = append(r.Missing, "base-not-current")
	}
	r.Ready = len(r.Missing) == 0
	return r
}
