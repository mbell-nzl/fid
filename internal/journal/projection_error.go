package journal

import (
	"errors"
	"fmt"
	"path/filepath"
)

// ProjectionError identifies a parsed Event whose projection failed, rather
// than a line rejected by replay's pre-scan. Unwrap preserves the cause.
type ProjectionError struct {
	EventID string
	File    string
	Line    int
	Err     error
}

func (err *ProjectionError) Error() string {
	if err == nil {
		return "<nil>"
	}
	return fmt.Sprintf("project event %q at %s:%d: %v", err.EventID, err.File, err.Line, err.Err)
}

func (err *ProjectionError) Unwrap() error {
	if err == nil {
		return nil
	}
	return err.Err
}

func locatedProjectionError(eventID, path string, line int, err error) error {
	file := filepath.ToSlash(path)
	var conflict *PreconditionConflictError
	if errors.As(err, &conflict) {
		conflict.File, conflict.Line = file, line
	}
	return &ProjectionError{EventID: eventID, File: file, Line: line, Err: err}
}
