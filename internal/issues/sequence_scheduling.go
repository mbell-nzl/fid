package issues

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/mbell-nzl/fid/internal/journal"
)

// SequenceSchedulingError identifies a supplied sequence that the task's epic
// scheduling forbids. An empty EpicID means the task is outside an epic.
type SequenceSchedulingError struct {
	EpicID   string
	Sequence int
}

func (err *SequenceSchedulingError) Error() string {
	why := "a task outside an epic has no sequence"
	if err.EpicID != "" {
		why = fmt.Sprintf("a task under prioritised epic %s takes a priority, not a sequence", err.EpicID)
	}
	return fmt.Sprintf("sequence %d is invalid: %s; %s", err.Sequence, why, err.repair())
}

func (err *SequenceSchedulingError) repair() string {
	if err.EpicID == "" {
		return "drop --sequence or add --epic <sequential-epic>"
	}
	return "drop --sequence"
}

func validateTaskSequenceScheduling(conn *sql.DB, epicID *string, sequence int) error {
	if epicID == nil {
		return &SequenceSchedulingError{Sequence: sequence}
	}
	var prioritised bool
	if err := conn.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM epic_metadata WHERE issue_id = ? AND scheduling = 'prioritised'
	)`, *epicID).Scan(&prioritised); err != nil {
		return fmt.Errorf("read epic scheduling: %w", err)
	}
	if prioritised {
		return &SequenceSchedulingError{EpicID: *epicID, Sequence: sequence}
	}
	return nil
}

func moveSequenceError(options MoveOptions, err error) error {
	var move *journal.IssueMoveError
	// Enrich only the resolver's scheduling refusal, keeping its authority and
	// other prerequisite refusals intact without changing journal admission.
	if options.Sequence != nil && errors.As(err, &move) && !move.Authority && move.Rule == "sequence is only valid for a sequential target epic" {
		return &SequenceSchedulingError{EpicID: options.EpicID, Sequence: *options.Sequence}
	}
	return err
}
