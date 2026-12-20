package doneeval

import (
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
)

func TestAssuredWithoutSeparateReview(t *testing.T) {
	t.Parallel()
	for _, tc := range []matrixCase{
		{"one review completes", func(*Snapshot) {}, "", "", "", Complete},
		{"primary missing", func(s *Snapshot) { s.Rounds = nil }, PrimaryGate, ReviewMissing, Missing, Refused},
		{"primary stale", func(s *Snapshot) { s.Rounds[0].Current = false }, PrimaryGate, ReviewStale, Stale, Refused},
		{"primary profiles missing", func(s *Snapshot) { s.Rounds[0].Profiles = nil }, PrimaryGate, ProfileMissing, Missing, Refused},
		{"approval missing", func(s *Snapshot) { s.Approval.State = "missing" }, ApprovalGate, ApprovalMissing, Missing, Refused},
		{"approval stale", func(s *Snapshot) { s.Approval.State = "stale" }, ApprovalGate, ApprovalStale, Stale, Refused},
		{"rollback missing", func(s *Snapshot) { s.GitHub.PR.Body = "" }, RollbackGate, RollbackMissing, Missing, Refused},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := completeSnapshot("assured", true)
			file, err := config.DecodeProject([]byte("[lanes.assured]\nseparate_review = false"))
			if err != nil {
				t.Fatal(err)
			}
			lane := file.Lanes["assured"]
			lane.Checks, lane.ChecksSet = s.Policy.Lanes["assured"].Checks, true
			s.Policy.Lanes["assured"] = lane
			s.Rounds = s.Rounds[:1]
			tc.edit(&s)
			got := Evaluate(s)
			if got.Status != tc.outcome || got.Gates[SeparateGate].Reason != NotRequired {
				t.Fatalf("outcome=%+v", got)
			}
			if tc.gate != "" && (got.Gates[tc.gate].Reason != tc.reason || got.Gates[tc.gate].State != tc.state) {
				t.Fatalf("gate %s=%+v", tc.gate, got.Gates[tc.gate])
			}
			work := DueReview(s)
			if work != nil && work.Stream == "separate" {
				t.Fatalf("served separate review: %+v", work)
			}
		})
	}
}
