package next

import (
	"github.com/mbell-nzl/fid/internal/decisionview"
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
	if task.Status == "in_review" && !observation.EpicMergeReconciliation {
		// Selection already evaluated the hand-off's waiver on this snapshot.
		if observation.Snapshot.Waiver.State == "current" {
			return pointer(observation.Snapshot.EffectiveLane()), nil
		}
		return task.Lane, nil
	}
	return decisionview.ReadTaskLane(root, conn, task.ID, task.StatusCategory, task.Lane)
}
