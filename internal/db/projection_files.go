package db

import (
	"database/sql"
	"fmt"
)

// ProjectionFile describes bytes applied from one canonical journal file.
type ProjectionFile struct {
	File         string
	Size         int64
	MtimeNS      int64
	AppliedBytes int64
	Digest       string
	RecordedAtNS int64
}

func ReadProjectionFiles(conn *sql.DB) ([]ProjectionFile, error) {
	rows, err := conn.Query(`SELECT file,size,mtime_ns,applied_bytes,digest,recorded_at_ns FROM projection_files ORDER BY file`)
	if err != nil {
		return nil, fmt.Errorf("read applied journal files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var files []ProjectionFile
	for rows.Next() {
		var file ProjectionFile
		if err := rows.Scan(&file.File, &file.Size, &file.MtimeNS, &file.AppliedBytes, &file.Digest, &file.RecordedAtNS); err != nil {
			return nil, fmt.Errorf("read applied journal file: %w", err)
		}
		files = append(files, file)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read applied journal files: %w", err)
	}
	return files, nil
}

func WriteProjectionFile(executor ProjectionMetaExecutor, file ProjectionFile) error {
	_, err := executor.Exec(`INSERT INTO projection_files (file,size,mtime_ns,applied_bytes,digest,recorded_at_ns) VALUES (?,?,?,?,?,?)
 ON CONFLICT(file) DO UPDATE SET size=excluded.size,mtime_ns=excluded.mtime_ns,applied_bytes=excluded.applied_bytes,digest=excluded.digest,recorded_at_ns=excluded.recorded_at_ns`, file.File, file.Size, file.MtimeNS, file.AppliedBytes, file.Digest, file.RecordedAtNS)
	if err != nil {
		return fmt.Errorf("record applied journal file %q: %w", file.File, err)
	}
	return nil
}
