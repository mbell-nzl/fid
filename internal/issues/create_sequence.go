package issues

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
)

// SequenceTakenError identifies the existing task and an available position in
// its epic. Cancelled tasks retain their sequence.
type SequenceTakenError struct {
	EpicID, IssueID        string
	Sequence, NextSequence int
}

func (err *SequenceTakenError) Error() string {
	return fmt.Sprintf("sequence %d in epic %s is already held by %s; next free sequence is %d", err.Sequence, err.EpicID, err.IssueID, err.NextSequence)
}

// MissingSequenceError identifies a sequential epic and an available position.
type MissingSequenceError struct {
	EpicID       string
	NextSequence int
}

func (err *MissingSequenceError) Error() string {
	return fmt.Sprintf("epic %s runs in sequence and requires --sequence", err.EpicID)
}

func validateCreateSequence(conn *sql.DB, options CreateOptions, request createRequest) error {
	if request.kind != "task" {
		return nil
	}
	if err := validateTaskSequenceScheduling(conn, request.parentID, options.Sequence); err != nil || options.Sequence == nil {
		return err
	}
	var holder string
	err := conn.QueryRow(`SELECT id FROM issues WHERE parent_id = ? AND sequence = ?`, *request.parentID, *options.Sequence).Scan(&holder)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read sequence holder: %w", err)
	}
	next, err := nextCreateSequence(conn, *request.parentID)
	if err != nil {
		return fmt.Errorf("find next free sequence: %w", err)
	}
	return &SequenceTakenError{EpicID: *request.parentID, IssueID: holder, Sequence: *options.Sequence, NextSequence: next}
}

func nextCreateSequence(conn *sql.DB, epic string) (int, error) {
	var highest int
	if err := conn.QueryRow(`SELECT coalesce(max(sequence), 0) FROM issues WHERE parent_id = ?`, epic).Scan(&highest); err != nil {
		return 0, err
	}
	// issue create's public --sequence domain ends at MaxInt32. Prefer appending,
	// as issue move does, but suggest a free gap if appending exceeds that domain.
	if highest < math.MaxInt32 {
		return highest + 1, nil
	}
	var next int
	err := conn.QueryRow(`SELECT min(candidate) FROM (
		SELECT 1 AS candidate UNION ALL
		SELECT sequence + 1 FROM issues WHERE parent_id = ? AND sequence < ?
	) WHERE NOT EXISTS (
		SELECT 1 FROM issues WHERE parent_id = ? AND sequence = candidate
	)`, epic, math.MaxInt32, epic).Scan(&next)
	return next, err
}
