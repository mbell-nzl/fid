package epicrun

import (
	"encoding/json"

	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// JudgeHolds counts the recorded calls on this task in this run. Reapproval
// keeps the run ID, while ordinary work and earlier runs have other targets.
func JudgeHolds(q reviewrecord.Queryer, task string, target epicrecord.TaskTarget) ([]reviewrecord.Round, error) {
	rows, err := q.Query(`SELECT r.record_json FROM review_rounds r JOIN handoffs h ON h.id=r.handoff_id AND h.task_id=r.task_id
 WHERE r.task_id=? AND json_extract(h.record_json,'$.target.run_id')=? AND json_extract(h.record_json,'$.target.branch')=?
 AND json_extract(r.record_json,'$.stream')='judge' AND json_extract(r.record_json,'$.verdict')='HOLD' ORDER BY r.rowid`, task, target.RunID, target.Branch)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var holds []reviewrecord.Round
	for rows.Next() {
		var raw string
		var round reviewrecord.Round
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &round); err != nil {
			return nil, err
		}
		holds = append(holds, round)
	}
	return holds, rows.Err()
}

// JudgeReturn identifies the first HOLD while its hand-off remains the one
// returned to the builder. The same receipt can travel through resumes.
type JudgeReturn struct {
	ID        string `json:"id"`
	HandoffID string `json:"handoff_id"`
	Reason    string `json:"reason"`
}

func ReturnedJudge(q reviewrecord.Queryer, task string, target epicrecord.TaskTarget) (*JudgeReturn, error) {
	holds, err := JudgeHolds(q, task, target)
	if err != nil || len(holds) != 1 {
		return nil, err
	}
	h, err := reviewrecord.LatestHandoff(q, task)
	if err != nil {
		return nil, err
	}
	if h.ID != holds[0].HandoffID || !target.Equal(h.Target) {
		return nil, nil
	}
	return &JudgeReturn{ID: holds[0].ID, HandoffID: h.ID, Reason: holds[0].Reason}, nil
}
