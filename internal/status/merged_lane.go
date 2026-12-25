package status

import (
	"github.com/mbell-nzl/fid/internal/decisionview"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func mergedLane(root string, conn reviewrecord.Queryer, h handoffrecord.Record, done bool) (string, error) {
	var waivers []decisionview.Waiver
	var err error
	if done {
		// Completion freezes the comparison, so historical git objects and
		// today's policy are not needed to display the lane done accepted.
		waivers, err = decisionview.ReadCompletionWaivers(conn, h.TaskID)
	} else {
		// Compare the merged hand-off, even if a newer hand-off exists. A
		// matching fingerprint retains a waiver across unchanged hand-offs.
		waivers, err = decisionview.ReadWaivers(root, conn, h)
	}
	if err != nil {
		return "", err
	}
	if w := decisionview.LatestWaiver(waivers); w != nil && w.Current {
		return w.Binding.Lane, nil
	}
	return h.Lane, nil
}
