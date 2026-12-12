package main

import (
	"errors"
	"path/filepath"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/journal"
)

func lockUnavailableFailure(err error) (cli.Failure, bool, error) {
	var unavailableErr *journal.LockUnavailableError
	if !errors.As(err, &unavailableErr) {
		return cli.Failure{}, false, nil
	}
	message := "project write lock is unavailable"
	if unavailableErr.RecoveryGuidance != "" {
		message += ": " + cli.EscapeControlText(unavailableErr.RecoveryGuidance)
	}
	failure, failureErr := cli.NewFailure(cli.CodeLockUnavailable, message, nil, map[string]any{
		"lock_path": filepath.ToSlash(unavailableErr.LockPath),
	})
	return failure, true, failureErr
}

func journalReplayFailure(err error) (cli.Failure, bool, error) {
	var projectionErr *journal.ProjectionError
	if errors.As(err, &projectionErr) {
		failure, failureErr := cli.NewFailure(cli.CodeProjectionFailed, "projection failed", nil, map[string]any{
			"journal_file": projectionErr.File,
			"line":         projectionErr.Line,
			"event_id":     projectionErr.EventID,
		})
		return failure, true, failureErr
	}

	var corruptErr *journal.CorruptJournalError
	if errors.As(err, &corruptErr) {
		details := map[string]any{"journal_file": corruptErr.File, "line": corruptErr.Line, "event_id": nil}
		var unsupported *journal.SchemaUnsupportedError
		if errors.As(err, &unsupported) {
			details["reason"], details["event_type"], details["event_id"] = "schema-unsupported", unsupported.EventType, unsupported.EventID
		}
		failure, failureErr := cli.NewFailure(cli.CodeJournalReplayStopped, "journal replay stopped", nil, details)
		return failure, true, failureErr
	}

	var conflictErr *journal.PreconditionConflictError
	if errors.As(err, &conflictErr) {
		failure, failureErr := cli.NewFailure(cli.CodeJournalReplayStopped, "journal replay stopped", nil, map[string]any{
			"journal_file": conflictErr.File,
			"line":         conflictErr.Line,
			"event_id":     conflictErr.EventID,
		})
		return failure, true, failureErr
	}

	return cli.Failure{}, false, nil
}
