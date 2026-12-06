package journal

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	fiddb "github.com/mbell-nzl/fid/internal/db"
)

// The canonical Event hash and raw line receipt were recorded together with
// this Event ID and checkpoint. Comparing the receipt verifies those bytes
// without decoding or admitting an already applied Event, including legacy
// noncanonical lines. Read backwards only as far as this line's beginning.
func checkpointMatches(conn *sql.DB, journalDir string, meta fiddb.ProjectionMeta) (bool, error) {
	var eventHash, lineHash string
	err := conn.QueryRow(`SELECT event_hash,line_hash FROM projection_event_ids WHERE event_id=?`, meta.LastEventID).Scan(&eventHash, &lineHash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read checkpoint receipt: %w", err)
	}
	if eventHash != meta.LastEventHash {
		return false, nil
	}
	raw, err := checkpointBytes(filepath.Join(journalDir, meta.JournalFile), meta.JournalOffset)
	if os.IsNotExist(err) || errors.Is(err, io.EOF) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return len(raw) > 0 && rawLineHash(raw) == lineHash, nil
}

func checkpointBytes(path string, offset int64) ([]byte, error) {
	if offset <= 0 {
		return nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer closeReplayFile(file)
	const block int64 = 4096
	var tail []byte
	for end := offset; end > 0 && len(tail) < journalLineBudget; {
		start := end - min(end, block)
		chunk := make([]byte, end-start)
		if _, err := file.ReadAt(chunk, start); err != nil {
			return nil, err
		}
		tail = append(chunk, tail...)
		end = start
		// Exclude the optional terminating newline when finding the start.
		search := bytes.TrimSuffix(tail, []byte("\n"))
		if index := bytes.LastIndexByte(search, '\n'); index >= 0 {
			return tail[index+1:], nil
		}
		if end == 0 {
			return tail, nil
		}
	}
	return nil, nil
}

func journalHasPendingBytes(journalDir string, meta fiddb.ProjectionMeta) (bool, error) {
	files, err := orderedJournalFiles(journalDir)
	if err != nil {
		return false, err
	}
	for _, name := range files {
		if name < meta.JournalFile {
			continue
		}
		start := int64(0)
		if name == meta.JournalFile {
			start = meta.JournalOffset
		}
		path := filepath.Join(journalDir, name)
		file, err := os.Open(path)
		if err != nil {
			return false, fmt.Errorf("open journal tail %q: %w", path, err)
		}
		_, err = file.Seek(start, io.SeekStart)
		var found bool
		if err == nil {
			var chunk [4096]byte
			for {
				n, readErr := file.Read(chunk[:])
				if len(bytes.TrimSpace(chunk[:n])) > 0 {
					found = true
					break
				}
				if readErr != nil {
					if !errors.Is(readErr, io.EOF) {
						err = readErr
					}
					break
				}
			}
		}
		closeReplayFile(file)
		if err != nil {
			return false, fmt.Errorf("read journal tail %q: %w", path, err)
		}
		if found {
			return true, nil
		}
	}
	return false, nil
}
