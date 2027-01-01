package reworkrecord

import (
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

type Limit struct {
	Count      int
	CIFailures int
	Cap        int64
	Allowance  *Allowance
}

func (r Limit) Reached() bool { return int64(r.Count) > r.Cap }

// ForHandoff counts review and CI returns against the frozen lane policy
// plus every person's allowance. Judge HOLDs have their own per-run limit.
func ForHandoff(q reviewrecord.Queryer, h handoffrecord.Record, p policy.Effective) (*Limit, error) {
	rounds, err := reviewrecord.Read(q, h.TaskID)
	if err != nil {
		return nil, err
	}
	r := &Limit{Cap: p.Lanes[h.Lane].ReworkCap}
	r.Cap, r.Allowance, err = Allowances(q, h.TaskID, r.Cap)
	if err != nil {
		return nil, err
	}
	r.CIFailures, err = mergerecord.CIFailureCount(q, h.TaskID)
	if err != nil {
		return nil, err
	}
	r.Count = r.CIFailures
	for _, round := range rounds {
		if round.Verdict == "CHANGES" {
			r.Count++
		}
	}
	return r, nil
}
