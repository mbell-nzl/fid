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
	// An EOF checkpoint without a newline ceases to end a physical line
	// when bytes are appended, even if those bytes begin with a newline.
	// Rebuild to validate the extended line and refresh its receipt/offset.
	var boundary [2]byte
	n, err := file.ReadAt(boundary[:], offset-1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if n == len(boundary) && boundary[0] != '\n' {
		return nil, nil
	}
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
			var lineLength int
			for {
				n, readErr := file.Read(chunk[:])
				if pendingChunkNeedsValidation(chunk[:n], &lineLength) {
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

// Blank lines can remain on the clean path only within the stored-line
// budget. Carry their byte length across chunks and reset at each newline;
// an oversized line takes catch-up's preflight for replay's exact refusal.
func pendingChunkNeedsValidation(chunk []byte, lineLength *int) bool {
	if len(bytes.TrimSpace(chunk)) > 0 {
		return true
	}
	for _, value := range chunk {
		if value == '\n' {
			*lineLength = 0
			continue
		}
		*lineLength += 1
		if !withinLineBudget(*lineLength) {
			return true
		}
	}
	return false
}
