package journal

import (
	"bufio"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	fiddb "github.com/mbell-nzl/fid/internal/db"
)

func checkpointLineNumber(conn *sql.DB, meta fiddb.ProjectionMeta) (int, error) {
	var line int
	err := conn.QueryRow(`SELECT line FROM projection_event_ids WHERE event_id=?`, meta.LastEventID).Scan(&line)
	if err != nil {
		return 0, fmt.Errorf("read checkpoint line number: %w", err)
	}
	return line, nil
}

// Preflight all pending lines before projecting any, preserving replay's
// stateful and shape refusals and their physical file/line locations.
func inspectPendingJournal(conn *sql.DB, journalDir string, meta fiddb.ProjectionMeta, tracker *aggregateSequenceTracker) (journalTail, error) {
	line, err := checkpointLineNumber(conn, meta)
	if err != nil {
		return journalTail{}, err
	}
	files, err := orderedJournalFiles(journalDir)
	if err != nil {
		return journalTail{}, err
	}
	tail := journalTail{HasEvents: true, File: meta.JournalFile, Offset: meta.JournalOffset}
	for _, name := range files {
		if name < meta.JournalFile {
			continue
		}
		offset, firstLine := int64(0), 0
		if name == meta.JournalFile {
			offset, firstLine = meta.JournalOffset, line
		}
		err := walkPendingFile(filepath.Join(journalDir, name), offset, firstLine, func(line int, offset int64, raw []byte) error {
			_, hasEvent, err := inspectCheckpointLine(filepath.Join(journalDir, name), line, offset, raw, tracker)
			if hasEvent {
				tail = journalTail{HasEvents: true, File: name, Offset: offset}
			}
			return err
		})
		if err != nil {
			return journalTail{}, err
		}
	}
	return tail, nil
}

func walkPendingFile(path string, offset int64, line int, visit func(int, int64, []byte) error) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open journal file %q: %w", path, err)
	}
	defer closeReplayFile(file)
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return fmt.Errorf("seek journal file %q: %w", path, err)
	}
	reader := bufio.NewReader(file)
	for {
		raw, readErr := reader.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return fmt.Errorf("read journal file %q: %w", path, readErr)
		}
		if len(raw) == 0 && errors.Is(readErr, io.EOF) {
			return nil
		}
		line++
		offset += int64(len(raw))
		if err := visit(line, offset, raw); err != nil {
			return err
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
	}
}

func catchUpJournal(conn *sql.DB, journalDir string, meta fiddb.ProjectionMeta) (ReplayStats, error) {
	tracker := newReplayTracker()
	tracker.projection = conn
	tail, err := inspectPendingJournal(conn, journalDir, meta, tracker)
	if err != nil {
		return ReplayStats{}, err
	}
	line, err := checkpointLineNumber(conn, meta)
	if err != nil {
		return ReplayStats{}, err
	}
	options := &ReplayOptions{StartFile: meta.JournalFile, StartOffset: meta.JournalOffset, startLine: line}
	return projectJournalFiles(journalDir, options, tail, func(input ProjectionInput) error { return ProjectEvent(conn, input) })
}
