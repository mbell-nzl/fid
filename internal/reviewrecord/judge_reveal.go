package reviewrecord

import (
	"encoding/json"
	"fmt"

	"github.com/mbell-nzl/fid/internal/handoffrecord"
)

// A person's call on a returned hand-off also reveals the inherited judge.
// Keep the original comparison forever once revealed. Later calls are examined
// in projection order, never by timestamps, and only through the same recorded
// default-update ancestry as currency. This requires no historical Git objects.
func firstJudgeCall(conn Queryer, r Round) (*PersonCall, error) {
	call, err := FirstCall(conn, r.HandoffID)
	if err != nil || r.Binding.Algorithm == "" {
		return call, err
	}
	rows, err := conn.Query(`SELECT h.record_json,c.handoff_id,c.verdict,c.actor,c.reason,c.source_id,c.at
		FROM merge_calls c JOIN handoffs h ON h.id=c.handoff_id
		WHERE h.task_id=? ORDER BY c.rowid`, r.TaskID)
	if err != nil {
		return nil, fmt.Errorf("read judge reveal calls: %w", err)
	}
	defer func() { _ = rows.Close() }()
	type candidate struct {
		handoff handoffrecord.Record
		call    PersonCall
	}
	candidates := []candidate{}
	for rows.Next() {
		var raw string
		var c candidate
		if err := rows.Scan(&raw, &c.call.HandoffID, &c.call.Verdict, &c.call.Actor, &c.call.Reason, &c.call.SourceID, &c.call.At); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &c.handoff); err != nil {
			return nil, err
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	for _, c := range candidates {
		if c.handoff.ID == r.HandoffID {
			return &c.call, nil
		}
		fp := c.handoff.JudgeBinding
		if fp == nil || fp.Base != c.handoff.Base || fp.Head != c.handoff.Head {
			continue
		}
		inherited, err := JudgeCurrent(conn, r, c.handoff, Bind(*fp))
		if err != nil {
			return nil, err
		}
		if inherited {
			return &c.call, nil
		}
	}
	return call, nil
}
