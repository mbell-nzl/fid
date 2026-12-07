package status

import (
	"fmt"

	"github.com/mbell-nzl/fid/internal/reviewpost"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func (r *Result) readPendingPosts(conn reviewrecord.Queryer) error {
	pending, err := reviewpost.Pending(conn)
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		return nil
	}
	// Journal recording order makes the first warning the oldest pending
	// round, including when only responses to that round remain unposted.
	rows, err := conn.Query(`SELECT id FROM review_rounds ORDER BY rowid`)
	if err != nil {
		return fmt.Errorf("read pending review order: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var round string
		if err := rows.Scan(&round); err != nil {
			return fmt.Errorf("read pending review order: %w", err)
		}
		if len(pending[round]) == 0 {
			continue
		}
		r.Warnings = append(r.Warnings, NewWarning("review-post-pending", fmt.Sprintf("PR comments pending for review %s", round), "fid review post "+round, map[string]any{"round_id": round, "pending": pending[round]}))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read pending review order: %w", err)
	}
	return nil
}

// textWarnings groups pending delivery into one item, keeping each round's
// warning intact for JSON. readPendingPosts puts the oldest round first.
func (r Result) textWarnings() []Warning {
	warnings := []Warning{}
	first, count := -1, 0
	for _, warning := range r.Warnings {
		if warning.Kind == "review-post-pending" {
			count++
			if first >= 0 {
				continue
			}
			first = len(warnings)
		}
		warnings = append(warnings, warning)
	}
	if first >= 0 {
		noun := "reviews"
		if count == 1 {
			noun = "review"
		}
		warnings[first].Summary = fmt.Sprintf("PR comments pending for %d %s", count, noun)
	}
	return warnings
}
