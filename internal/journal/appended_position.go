package journal

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"

	fiddb "github.com/mbell-nzl/fid/internal/db"
)

// Live append records the physical line number using only bytes after the
// previous checkpoint. Blank lines count, just as they do during replay.
func appendedLineNumber(journalDir, name string, meta fiddb.ProjectionMeta) (int, error) {
	file, err := os.Open(filepath.Join(journalDir, name))
	if err != nil {
		return 0, fmt.Errorf("open appended line: %w", err)
	}
	defer closeReplayFile(file)
	var line int
	if name == meta.JournalFile {
		// The preceding receipt belongs to the installed projection. Read
		// its line separately at the call site, then add only the suffix.
		if _, err := file.Seek(meta.JournalOffset, io.SeekStart); err != nil {
			return 0, fmt.Errorf("seek appended line: %w", err)
		}
	}
	var chunk [4096]byte
	for {
		n, readErr := file.Read(chunk[:])
		line += bytes.Count(chunk[:n], []byte("\n"))
		if readErr != nil {
			if readErr != io.EOF {
				return 0, fmt.Errorf("read appended line: %w", readErr)
			}
			return line, nil
		}
	}
}
