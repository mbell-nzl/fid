package journal

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	fiddb "github.com/mbell-nzl/fid/internal/db"
)

// Two seconds covers the coarse timestamps of FAT as well as filesystems
// with second or subsecond precision. Recent files are always rehashed.
const journalStatGranularity = 2 * time.Second

type appliedFilesCheck struct {
	changed []string
	// An unrecorded earlier file requires rebuild, but is not an edit to
	// an applied file and must not add that warning to command output.
	inserted  bool
	refreshed []fiddb.ProjectionFile
}

// Both live append paths advance file records with the Event and checkpoint.
// On rollover, the old checkpoint and intervening blank files become complete.
func projectAppendedEvent(lock *WriteLock, conn *sql.DB, event Event) error {
	eventHash, err := HashEvent(event)
	if err != nil {
		return fmt.Errorf("project appended Event %q: hash: %w", event.EventID, err)
	}
	journalDir := filepath.Join(lock.ledgerDir, "journal")
	name := event.OccurredAt.UTC().Format("2006-01-02") + ".jsonl"
	info, err := os.Stat(filepath.Join(journalDir, name))
	if err != nil {
		return fmt.Errorf("stat appended journal file %q: %w", name, err)
	}
	record, err := hashAppliedFile(filepath.Join(journalDir, name), info.Size())
	if err != nil {
		return err
	}
	meta, _, err := fiddb.ReadProjectionMeta(conn)
	if err != nil {
		return err
	}
	completed, err := completedAppliedFiles(journalDir, meta.JournalFile, name)
	if err != nil {
		return err
	}
	line, err := appendedLineNumber(journalDir, name, meta)
	if err != nil {
		return err
	}
	if name == meta.JournalFile {
		previousLine, err := checkpointLineNumber(conn, meta)
		if err != nil {
			return err
		}
		line += previousLine
	}
	// An append can share its physical line with an unterminated whitespace
	// tail. Record those bytes too, as replay and checkpoint matching do.
	raw, err := checkpointBytes(filepath.Join(journalDir, name), record.AppliedBytes)
	if err != nil {
		return fmt.Errorf("read appended journal line %q: %w", name, err)
	}
	return ProjectEvent(conn, ProjectionInput{Event: event, EventHash: eventHash, LineHash: rawLineHash(raw), File: name, Line: line, Offset: record.AppliedBytes, AppliedFile: &record, CompletedFiles: completed})
}

func completedAppliedFiles(journalDir, previous, next string) ([]fiddb.ProjectionFile, error) {
	if previous == next {
		return nil, nil
	}
	files, err := orderedJournalFiles(journalDir)
	if err != nil {
		return nil, err
	}
	var completed []fiddb.ProjectionFile
	for _, name := range files {
		if name < previous || name >= next {
			continue
		}
		path := filepath.Join(journalDir, name)
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("stat completed journal file %q: %w", path, err)
		}
		record, err := hashAppliedFile(path, info.Size())
		if err != nil {
			return nil, err
		}
		completed = append(completed, record)
	}
	return completed, nil
}

func checkAppliedFiles(conn *sql.DB, journalDir, checkpointFile string) (appliedFilesCheck, error) {
	files, err := fiddb.ReadProjectionFiles(conn)
	if err != nil {
		return appliedFilesCheck{}, err
	}
	var result appliedFilesCheck
	recorded := make(map[string]bool, len(files))
	for _, file := range files {
		recorded[file.File] = true
	}
	names, err := orderedJournalFiles(journalDir)
	if err != nil {
		return result, err
	}
	for _, name := range names {
		if name < checkpointFile && !recorded[name] {
			result.inserted = true
		}
	}
	for _, stored := range files {
		path := filepath.Join(journalDir, stored.File)
		info, err := os.Stat(path)
		if os.IsNotExist(err) {
			result.changed = append(result.changed, path)
			continue
		}
		if err != nil {
			return result, fmt.Errorf("stat applied journal file %q: %w", path, err)
		}
		if info.Size() < stored.AppliedBytes {
			result.changed = append(result.changed, path)
			continue
		}
		applied := stored.AppliedBytes
		if stored.File != checkpointFile {
			// Only the checkpoint may grow by ordinary append. Completed files
			// cover every byte, including any history inserted after projection.
			applied = info.Size()
		}
		if applied == stored.AppliedBytes && info.Size() == stored.Size && info.ModTime().UnixNano() == stored.MtimeNS && stored.RecordedAtNS-stored.MtimeNS > int64(journalStatGranularity) {
			continue
		}
		current, err := hashAppliedFile(path, applied)
		if err != nil {
			return result, err
		}
		if current.Digest != stored.Digest {
			result.changed = append(result.changed, path)
			continue
		}
		result.refreshed = append(result.refreshed, current)
	}
	return result, nil
}

func hashAppliedFile(path string, applied int64) (fiddb.ProjectionFile, error) {
	file, err := os.Open(path)
	if err != nil {
		return fiddb.ProjectionFile{}, fmt.Errorf("open applied journal file %q: %w", path, err)
	}
	defer closeReplayFile(file)
	// Capture the clock before the read: a concurrent edit cannot become an
	// old, trusted stat merely because hashing took a long time.
	recorded := time.Now().UnixNano()
	info, err := file.Stat()
	if err != nil {
		return fiddb.ProjectionFile{}, fmt.Errorf("stat applied journal file %q: %w", path, err)
	}
	digest := sha256.New()
	if _, err := io.CopyN(digest, file, applied); err != nil {
		return fiddb.ProjectionFile{}, fmt.Errorf("hash applied journal file %q: %w", path, err)
	}
	return fiddb.ProjectionFile{File: filepath.Base(path), Size: info.Size(), MtimeNS: info.ModTime().UnixNano(), AppliedBytes: applied, Digest: fmt.Sprintf("sha256:%x", digest.Sum(nil)), RecordedAtNS: recorded}, nil
}

func refreshAppliedFileStats(conn *sql.DB, files []fiddb.ProjectionFile) error {
	if len(files) == 0 {
		return nil
	}
	tx, err := conn.Begin()
	if err != nil {
		return fmt.Errorf("begin applied journal stat refresh: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, file := range files {
		// The caller holds the journal lock. Keep the prefix guard so a
		// stale stat can never overwrite a checkpoint that has advanced.
		if _, err := tx.Exec(`UPDATE projection_files SET size=?,mtime_ns=?,recorded_at_ns=? WHERE file=? AND applied_bytes=? AND digest=?`, file.Size, file.MtimeNS, file.RecordedAtNS, file.File, file.AppliedBytes, file.Digest); err != nil {
			return fmt.Errorf("refresh applied journal stat: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit applied journal stat refresh: %w", err)
	}
	return nil
}
