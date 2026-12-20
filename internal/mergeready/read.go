package mergeready

import (
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// Read uses one projection snapshot supplied by the caller. Review requirements
// remain frozen at hand-off; delegation and GitHub check names use today's
// trusted policy, so disabling auto_merge takes effect for existing hand-offs.
// A result is returned for every unmerged task in review, even while gates are
// missing. Other issues have no merge readiness.
func Read(root string, conn reviewrecord.Queryer, task string) (*Result, error) {
	s, err := doneeval.GatherReviews(root, conn, task, nil)
	var failure *fingerprint.Failure
	if err != nil && !errors.As(err, &failure) {
		return nil, fmt.Errorf("read merge reviews: %w", err)
	}
	if s.Task.Kind != "task" || s.Task.State != "in_review" || s.Handoff == nil {
		return nil, nil
	}
	var merged int
	if err := conn.QueryRow(`SELECT count(*) FROM merge_observations WHERE task_id=?`, task).Scan(&merged); err != nil {
		return nil, fmt.Errorf("read merge observations: %w", err)
	}
	if merged != 0 {
		return nil, nil
	}
	input := snapshot{reviews: s, reviewsAvailable: err == nil}
	if loaded, err := policy.Load(root); err == nil {
		input.policy = &loaded.Effective
	}
	if source, err := policy.DefaultSource(root); err == nil {
		input.defaultCommit = source.Commit
	}
	rounds, err := reviewrecord.Read(conn, task)
	if err != nil {
		return nil, fmt.Errorf("read merge judge: %w", err)
	}
	for _, round := range rounds {
		if round.Stream == "judge" && round.HandoffID == s.Handoff.ID {
			input.judge = &round
		}
	}
	hold, err := reviewrecord.LatestHold(conn, s.Handoff.ID)
	if err != nil {
		return nil, fmt.Errorf("read merge hold: %w", err)
	}
	input.held = hold != nil
	result := evaluate(input)
	return &result, nil
}
