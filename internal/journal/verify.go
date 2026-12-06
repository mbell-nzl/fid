package journal

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
)

const MaxValidationFindings = 100

var errValidationStopped = errors.New("journal validation finding limit reached")

// ValidateJournal applies replay's rules to every Event without touching the
// installed projection or journal. Accepted Events build an in-memory state;
// rejected Events are absent from both that state and the sequence trackers.
// File I/O and setup failures are returned separately from line findings.
func ValidateJournal(journalDir string, migrationsFS fs.FS) ([]*CorruptJournalError, error) {
	files, err := orderedJournalFiles(journalDir)
	if err != nil {
		return nil, err
	}
	conn, cleanup, err := newValidationProjection(migrationsFS)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	tracker := newReplayTracker()
	findings := make([]*CorruptJournalError, 0)
	for _, fileName := range files {
		path := filepath.Join(journalDir, fileName)
		err := walkJournalFile(path, func(line int, offset int64, raw []byte) error {
			if err := validateJournalLine(conn, tracker, path, line, offset, raw); err != nil {
				if len(findings) > 0 {
					err = fmt.Errorf("after an earlier failure (rejected Events are treated as absent): %w", err)
				}
				if len(findings) == MaxValidationFindings-1 {
					err = fmt.Errorf("%w; validation stopped at 100 journal findings", err)
				}
				findings = append(findings, &CorruptJournalError{File: filepath.ToSlash(path), Line: line, Err: err})
				if len(findings) == MaxValidationFindings {
					return errValidationStopped
				}
			}
			return nil
		})
		if errors.Is(err, errValidationStopped) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return findings, nil
}

func validateJournalLine(conn *sql.DB, tracker *aggregateSequenceTracker, path string, line int, offset int64, raw []byte) error {
	stored, checkpoint, hasEvent, err := inspectEventLine(path, line, raw)
	if err != nil {
		var corrupt *CorruptJournalError
		if errors.As(err, &corrupt) {
			return corrupt.Err
		}
		return err
	}
	if !hasEvent {
		return nil
	}
	if err := tracker.check(stored); err != nil {
		return err
	}
	upgraded, err := UpgradeToCurrent(stored)
	if err != nil {
		return fmt.Errorf("upgrade event %q from %s:%d: %w", stored.EventID, filepath.Base(path), line, err)
	}
	if err := ProjectEvent(conn, ProjectionInput{Event: upgraded, EventHash: checkpoint.EventHash, File: filepath.Base(path), Line: line, Offset: offset}); err != nil {
		var conflict *PreconditionConflictError
		if errors.As(err, &conflict) {
			conflict.File = filepath.ToSlash(path)
			return err
		}
		return fmt.Errorf("project event %q: %w", upgraded.EventID, err)
	}
	return tracker.add(stored)
}
