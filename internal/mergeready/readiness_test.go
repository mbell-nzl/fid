package mergeready

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func readySnapshot() snapshot {
	p := &policy.Effective{TestAdequacySet: true, RequiredGitHubChecks: []string{"quality"}, Lanes: map[string]config.Lane{"standard": {AutoMerge: true}}}
	s := doneeval.Snapshot{Task: doneeval.Task{ID: "FID-task", Kind: "task", State: "in_review", Lane: "standard"},
		Handoff: &handoffrecord.Record{View: handoffrecord.View{ID: "HOF-current", Base: "base", Head: "head"}, TaskID: "FID-task", Lane: "standard"}, Policy: p,
		Rounds: []reviewrecord.RoundView{{Round: reviewrecord.Round{TaskID: "FID-task", Stream: "primary", Profiles: []string{"code"}, Verdict: "APPROVE"}, Current: true}}}
	return snapshot{reviews: s, reviewsAvailable: true, policy: p, defaultCommit: "base",
		judge: &reviewrecord.Round{TaskID: "FID-task", HandoffID: "HOF-current", Stream: "judge", Verdict: "MERGE"}}
}

func TestMergeReadinessConditions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, missing string
		change        func(*snapshot)
	}{
		{"ready", "", func(*snapshot) {}},
		{"stopped", "automatic-merges-stopped", func(s *snapshot) { s.stopped = true }},
		{"auto merge off", "auto-merge-disabled", func(s *snapshot) { s.policy.Lanes["standard"] = config.Lane{} }},
		{"lane raised after handoff", "lane-changed", func(s *snapshot) {
			s.reviews.Handoff.Lane = "routine"
			s.policy.Lanes["routine"] = config.Lane{AutoMerge: true}
		}},
		{"assured", "assured-lane lane-changed", func(s *snapshot) { s.reviews.Task.Lane = "assured" }},
		{"assured handoff", "assured-lane lane-changed", func(s *snapshot) {
			s.reviews.Handoff.Lane = "assured"
			off := false
			s.policy.Lanes["assured"] = config.Lane{SeparateReview: &off}
		}},
		{"missing checks", "github-checks-not-configured", func(s *snapshot) { s.policy.RequiredGitHubChecks = nil }},
		{"empty checks", "github-checks-not-configured", func(s *snapshot) { s.policy.RequiredGitHubChecks = []string{} }},
		{"missing review", "reviews-not-approved", func(s *snapshot) { s.reviews.Rounds = nil }},
		{"stale review", "reviews-not-approved", func(s *snapshot) { s.reviews.Rounds[0].Current = false }},
		{"closed changes still need approval", "reviews-not-approved", func(s *snapshot) { s.reviews.Rounds[0].Verdict = "CHANGES" }},
		{"missing profile", "reviews-not-approved", func(s *snapshot) { s.reviews.Rounds[0].Profiles = nil }},
		{"open major", "reviews-not-approved", func(s *snapshot) { s.reviews.OpenMajors = []reviewrecord.Finding{{ID: "FND-open"}} }},
		{"unavailable comparison", "reviews-not-approved", func(s *snapshot) { s.reviewsAvailable = false }},
		{"missing judge", "judge-not-merge", func(s *snapshot) { s.judge = nil }},
		{"judge hold", "judge-not-merge", func(s *snapshot) { s.judge.Verdict = "HOLD" }},
		{"stale judge", "judge-not-merge", func(s *snapshot) { s.judge.HandoffID = "HOF-old" }},
		{"merge hold", "merge-held", func(s *snapshot) { s.held = true }},
		{"behind default", "base-not-current", func(s *snapshot) { s.defaultCommit = "new-base" }},
		{"unknown default", "base-not-current", func(s *snapshot) { s.defaultCommit = "" }},
		{"unavailable policy", "policy-unavailable", func(s *snapshot) { s.policy = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := readySnapshot()
			tc.change(&s)
			got := evaluate(s)
			want := strings.Fields(tc.missing)
			if got.Ready != (len(want) == 0) || got.Head != "head" || !reflect.DeepEqual(got.Missing, want) {
				t.Fatalf("readiness=%+v, want missing=%v", got, want)
			}
		})
	}
}

func TestAssuredDefaultBehindEvidenceConditions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*snapshot)
		want   bool
	}{
		{"reviewed", func(*snapshot) {}, true},
		{"judge hold", func(s *snapshot) { s.judge.Verdict = "HOLD" }, true},
		{"no delegation or check names", func(s *snapshot) {
			s.policy.RequiredGitHubChecks = nil
			s.stopped = true
		}, true},
		{"task lane differs", func(s *snapshot) { s.reviews.Task.Lane = "standard" }, false},
		{"handoff lane differs", func(s *snapshot) { s.reviews.Handoff.Lane = "standard" }, false},
		{"policy unavailable", func(s *snapshot) { s.policy = nil }, false},
		{"default unknown", func(s *snapshot) { s.defaultCommit = "" }, false},
		{"default current", func(s *snapshot) { s.defaultCommit = s.reviews.Handoff.Base }, false},
		{"reviews unavailable", func(s *snapshot) { s.reviewsAvailable = false }, false},
		{"separate review missing", func(s *snapshot) { s.reviews.Rounds = s.reviews.Rounds[:1] }, false},
		{"major open", func(s *snapshot) { s.reviews.OpenMajors = []reviewrecord.Finding{{ID: "FND-open"}} }, false},
		{"judge missing", func(s *snapshot) { s.judge = nil }, false},
		{"judge stale", func(s *snapshot) { s.judge.HandoffID = "HOF-old" }, false},
		{"judge inherited", func(s *snapshot) { s.judge.HandoffID, s.judgeInherited = "HOF-old", true }, true},
		{"merge held", func(s *snapshot) { s.held = true }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := readySnapshot()
			s.reviews.Task.Lane, s.reviews.Handoff.Lane = "assured", "assured"
			s.policy.Lanes["assured"] = config.Lane{}
			s.defaultCommit = "new-base"
			s.reviews.Rounds[0].ID = "RND-primary"
			s.reviews.Rounds[0].Reviewer.SessionID = "primary-session"
			separate := s.reviews.Rounds[0]
			separate.ID, separate.Stream, separate.Reviewer.SessionID = "RND-separate", "separate", "separate-session"
			s.reviews.Rounds = append(s.reviews.Rounds, separate)
			tc.change(&s)
			got := evaluate(s)
			if got.DefaultBehind() != tc.want || got.Ready {
				t.Fatalf("readiness=%+v, want update=%t and automatic merge refused", got, tc.want)
			}
		})
	}
}
