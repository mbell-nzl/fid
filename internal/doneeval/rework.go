package doneeval

import (
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reworkrecord"
)

type ReworkLimit = reworkrecord.Limit

// ReadReworkLimit counts both review streams and CI returns over the task's whole history, against
// the policy and raised lane frozen at its latest hand-off, plus every rework
// allowance. No git is needed.
func ReadReworkLimit(conn reviewrecord.Queryer, task string) (*ReworkLimit, error) {
	s, err := reviewBase(conn, task)
	if err != nil || s.Task.State != "in_progress" {
		return nil, err
	}
	return ReworkLimitForHandoff(conn, s)
}

// ReworkLimitForHandoff also serves a legacy in-review task about to return
// to its builder. Its earlier CHANGES rounds already count toward the cap.
func ReworkLimitForHandoff(conn reviewrecord.Queryer, s Snapshot) (*ReworkLimit, error) {
	if s.Handoff == nil || s.Policy == nil {
		return nil, nil
	}
	return reworkrecord.ForHandoff(conn, *s.Handoff, *s.Policy)
}
