package decisionview

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// ReadTaskLane reads the effective lane for a task row. Hand-off raises
// are already in the recorded issue lane. Started work uses the latest
// hand-off, completed work its completion receipt, and other work its
// recorded lane.
func ReadTaskLane(root string, conn reviewrecord.Queryer, task, category string, recorded *string) (*string, error) {
	var waivers []Waiver
	var err error
	switch category {
	case "started":
		waivers, err = readStartedWaivers(root, conn, task)
	case "completed":
		waivers, err = ReadCompletionWaivers(conn, task)
	}
	if err != nil {
		return nil, err
	}
	if waiver := LatestWaiver(waivers); waiver != nil && waiver.Current {
		return &waiver.Binding.Lane, nil
	}
	if category == "completed" {
		// MERGED describes the hand-off that actually merged, even if the
		// issue's lane was raised later. Older done tasks may have no merge.
		merge, err := mergerecord.LatestMerge(conn, task)
		if errors.Is(err, sql.ErrNoRows) {
			return recorded, nil
		}
		if err != nil {
			return nil, err
		}
		h, err := ReadMergedHandoff(conn, merge)
		if errors.Is(err, sql.ErrNoRows) {
			return recorded, nil
		}
		if err != nil {
			return nil, err
		}
		return &h.Lane, nil
	}
	return recorded, nil
}

// ReadMergedHandoff reads the immutable hand-off named by a merge.
func ReadMergedHandoff(conn reviewrecord.Queryer, merge mergerecord.Merge) (handoffrecord.Record, error) {
	var h handoffrecord.Record
	var raw string
	if err := conn.QueryRow(`SELECT record_json FROM handoffs WHERE id=?`, merge.HandoffID).Scan(&raw); err != nil {
		return h, err
	}
	err := json.Unmarshal([]byte(raw), &h)
	return h, err
}

func readStartedWaivers(root string, conn reviewrecord.Queryer, task string) ([]Waiver, error) {
	h, err := reviewrecord.LatestHandoff(conn, task)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	waivers, err := ReadWaivers(root, conn, h)
	var unavailable *fingerprint.Failure
	if errors.As(err, &unavailable) {
		return nil, nil
	}
	return waivers, err
}
