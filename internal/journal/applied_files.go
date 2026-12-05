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
	changed   []string
	refreshed []fiddb.ProjectionFile
}

func checkAppliedFiles(conn *sql.DB, journalDir string) (appliedFilesCheck, error) {
	files, err := fiddb.ReadProjectionFiles(conn)
	if err != nil {
		return appliedFilesCheck{}, err
	}
	var result appliedFilesCheck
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
		if info.Size() == stored.Size && info.ModTime().UnixNano() == stored.MtimeNS && stored.RecordedAtNS-stored.MtimeNS > int64(journalStatGranularity) {
			continue
		}
		current, err := hashAppliedFile(path, stored.AppliedBytes)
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
		// A fresh reader need not wait for the journal lock just to refresh a
		// stat. Never overwrite a prefix advanced by a concurrent writer.
		if _, err := tx.Exec(`UPDATE projection_files SET size=?,mtime_ns=?,recorded_at_ns=? WHERE file=? AND applied_bytes=? AND digest=?`, file.Size, file.MtimeNS, file.RecordedAtNS, file.File, file.AppliedBytes, file.Digest); err != nil {
			return fmt.Errorf("refresh applied journal stat: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit applied journal stat refresh: %w", err)
	}
	return nil
}
