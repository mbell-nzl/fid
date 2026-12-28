package mergeready

import (
	"errors"
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// Read uses one projection snapshot supplied by the caller. Review requirements
// remain frozen at hand-off; delegation and GitHub check names use today's
// trusted policy, so disabling auto_merge takes effect for existing hand-offs.
// A result is returned for every unmerged task in review, even while gates are
// missing. Other issues have no merge readiness.
func Read(root string, conn reviewrecord.Queryer, task string) (*Result, error) {
	return read(root, conn, task, nil, nil, "", false)
}

// ReadForDisplay keeps the recorded judge verdict sealed for Assured work
// until the first qualifying person call. Its automatic merge is already
// forbidden by the lane, regardless of the judge's verdict.
func ReadForDisplay(root string, conn reviewrecord.Queryer, task string) (*Result, error) {
	return read(root, conn, task, nil, nil, "", true)
}

// Recorded re-evaluates an intent against journal evidence without git or files.
func Recorded(conn reviewrecord.Queryer, intent mergerecord.Intent) (*Result, error) {
	fp := fingerprint.Result{Algorithm: intent.Binding.Algorithm, Fingerprint: intent.Binding.Fingerprint, Base: intent.Binding.Base, Head: intent.Binding.Head}
	return RecordedEvidence(conn, intent.TaskID, fp, intent.Policy, intent.DefaultCommit)
}

// RecordedEvidence applies the merge and default-update conditions to an
// offline observation, including a reviewed Assured builder return.
func RecordedEvidence(conn reviewrecord.Queryer, task string, fp fingerprint.Result, p policy.Effective, defaultCommit string) (*Result, error) {
	return read("", conn, task, &fp, &p, defaultCommit, false)
}

func read(root string, conn reviewrecord.Queryer, task string, fp *fingerprint.Result, recorded *policy.Effective, recordedDefault string, forDisplay bool) (*Result, error) {
	s, err := doneeval.GatherReviews(root, conn, task, fp)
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
	if recorded != nil {
		input.policy = recorded
		input.defaultCommit = recordedDefault
	} else if loaded, err := policy.Load(root); err == nil {
		input.policy = &loaded.Effective
	}
	if recorded == nil {
		if source, err := policy.DefaultSource(root); err == nil {
			input.defaultCommit = source.Commit
		}
	}
	rounds, err := reviewrecord.Read(conn, task)
	if err != nil {
		return nil, fmt.Errorf("read merge judge: %w", err)
	}
	for _, round := range rounds {
		if round.Stream == "judge" {
			current, err := reviewrecord.JudgeCurrent(conn, round, *s.Handoff, reviewrecord.Bind(s.Fingerprint))
			if err != nil {
				return nil, err
			}
			if current {
				input.judge = &round
				input.judgeInherited = round.HandoffID != s.Handoff.ID
			}
		}
	}
	hold, err := reviewrecord.LatestHold(conn, s.Handoff.ID)
	if err != nil {
		return nil, fmt.Errorf("read merge hold: %w", err)
	}
	input.held = hold != nil
	stop, err := mergerecord.ActiveStop(conn)
	if err != nil {
		return nil, fmt.Errorf("read automatic merge stop: %w", err)
	}
	input.stopped = stop != ""
	result := evaluate(input)
	if forDisplay && input.judge != nil && (s.Task.Lane == "assured" || s.Handoff.Lane == "assured") {
		view, err := reviewrecord.VisibleRound(conn, *input.judge)
		if err != nil {
			return nil, err
		}
		if view.Sealed {
			result.Missing = slices.DeleteFunc(result.Missing, func(reason string) bool { return reason == "judge-not-merge" })
		}
	}
	return &result, nil
}
