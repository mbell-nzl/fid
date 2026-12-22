package next

import (
	"database/sql"
	"errors"

	"github.com/mbell-nzl/fid/internal/decisionview"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func readLanes(root string, conn reviewrecord.Queryer, tasks []issues.WorkTask, reviews map[string]reviewCandidate) (map[string]*string, error) {
	lanes := make(map[string]*string, len(tasks))
	for _, task := range tasks {
		lane, err := taskLane(root, conn, task, reviews[task.ID].observation)
		if err != nil {
			return nil, err
		}
		lanes[task.ID] = lane
	}
	return lanes, nil
}

func taskLane(root string, conn reviewrecord.Queryer, task issues.WorkTask, observation ReviewObservation) (*string, error) {
	// A hand-off's raise updates the issue lane in the same event.
	if task.Status == "in_review" {
		// Selection already evaluated the hand-off's waiver on this snapshot.
		if observation.Snapshot.Waiver.State == "current" {
			return pointer(observation.Snapshot.EffectiveLane()), nil
		}
		return task.Lane, nil
	}
	if task.StatusCategory != "started" {
		return task.Lane, nil
	}
	// Show still compares against the latest hand-off during rework.
	h, err := reviewrecord.LatestHandoff(conn, task.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return task.Lane, nil
	}
	if err != nil {
		return nil, err
	}
	waivers, err := decisionview.ReadWaivers(root, conn, h)
	var unavailable *fingerprint.Failure
	if errors.As(err, &unavailable) {
		return task.Lane, nil
	}
	if waiver := decisionview.LatestWaiver(waivers); waiver != nil && waiver.Current {
		return &waiver.Binding.Lane, nil
	}
	return task.Lane, err
}
