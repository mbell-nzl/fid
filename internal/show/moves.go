package show

import (
	"encoding/json"
	"fmt"

	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

type Move struct {
	journal.IssueMove
	At string `json:"occurred_at"`
}

func (result *Result) readMoves(root string) error {
	if result.Issue.Kind != "task" {
		return nil
	}
	conn, err := reviewwork.OpenProjection(root)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	rows, err := conn.Query(`SELECT details,occurred_at FROM activity_log WHERE ref_type='issue' AND ref_id=? AND event='issue-moved' ORDER BY rowid`, result.Issue.ID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var m Move
		var raw string
		if err := rows.Scan(&raw, &m.At); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &m.IssueMove); err != nil {
			return fmt.Errorf("decode task move: %w", err)
		}
		result.Moves = append(result.Moves, m)
	}
	return rows.Err()
}
