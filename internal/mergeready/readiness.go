// Package mergeready evaluates the ledger conditions for a delegated merge
// and for refreshing a reviewed hand-off that is behind the default branch.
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
	assuredBehind        bool
}

// DefaultBehind permits a builder update for delegated work ready except for
// its base, or reviewed Assured work that needs an up-to-date hand-off.
func (r *Result) DefaultBehind() bool {
	return r != nil && (r.assuredBehind || len(r.Missing) == 1 && r.Missing[0] == "base-not-current")
}

type snapshot struct {
	reviews          doneeval.Snapshot
	reviewsAvailable bool
	policy           *policy.Effective
	defaultCommit    string
	judge            *reviewrecord.Round
	judgeInherited   bool
	held             bool
	stopped          bool
}

func evaluate(s snapshot) Result {
	h := s.reviews.Handoff
	r := Result{Head: h.Head, Missing: []string{}, RequiredGitHubChecks: []string{}}
	if s.stopped {
		r.Missing = append(r.Missing, "automatic-merges-stopped")
	}
	assured := s.reviews.Task.Lane == "assured" || h.Lane == "assured"
	if assured {
		r.Missing = append(r.Missing, "assured-lane")
	}
	if s.reviews.Task.Lane != h.Lane {
		r.Missing = append(r.Missing, "lane-changed")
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
	if !s.reviewsAvailable || !reviewsApproved(s.reviews) {
		r.Missing = append(r.Missing, "reviews-not-approved")
	}
	judgeCurrent := s.judge != nil && (s.judge.HandoffID == h.ID || s.judgeInherited)
	if !judgeCurrent || s.judge.Verdict != "MERGE" {
		r.Missing = append(r.Missing, "judge-not-merge")
	}
	if s.held {
		r.Missing = append(r.Missing, "merge-held")
	}
	if s.defaultCommit == "" || h.Base != s.defaultCommit {
		r.Missing = append(r.Missing, "base-not-current")
	}
	// Assured work needs the same refresh before a person's merge. Its judge
	// must have finished, but either verdict and either approval state allow
	// the update. Delegation and GitHub check names govern automatic merges.
	r.assuredBehind = s.reviews.Task.Lane == "assured" && h.Lane == "assured" &&
		s.policy != nil && s.defaultCommit != "" && h.Base != s.defaultCommit &&
		s.reviewsAvailable && doneeval.ReviewsDone(s.reviews) && judgeCurrent && !s.held
	r.Ready = len(r.Missing) == 0
	return r
}

// Delegated merges require an explicit APPROVE from every required stream,
// in addition to completion's review gates (which accept person-closed majors).
func reviewsApproved(s doneeval.Snapshot) bool {
	if !doneeval.ReviewsDone(s) {
		return false
	}
	h := *s.Handoff
	h.Lane = s.EffectiveLane()
	profiles, err := reviewrecord.RequiredProfiles(h, *s.Policy)
	if err != nil {
		return false
	}
	if len(profiles) == 0 {
		return true
	}
	approved := map[string]bool{}
	for _, round := range s.Rounds {
		if round.TaskID == s.Task.ID && round.Current {
			approved[round.Stream] = round.Verdict == "APPROVE"
		}
	}
	separate := h.Lane == "assured" && s.Policy.Lanes["assured"].SeparateReviewRequired()
	return approved["primary"] && (!separate || approved["separate"])
}
