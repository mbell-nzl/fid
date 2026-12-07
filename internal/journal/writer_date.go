package journal

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	fiddb "github.com/mbell-nzl/fid/internal/db"
)

// Imported numbered pieces have no date in their name. Read their last
// applied Event's date from its receipt, then inspect only unprojected bytes.
func projectedLastEventDate(path string) (date string, found, projected bool, err error) {
	dbPath := filepath.Join(filepath.Dir(filepath.Dir(path)), "fid.sqlite")
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		return "", false, false, nil
	}
	conn, err := fiddb.Open(dbPath)
	if err != nil {
		return "", false, false, err
	}
	defer closeReplayDB(conn)
	meta, exists, err := fiddb.ReadProjectionMeta(conn)
	if err != nil {
		return "", false, false, err
	}
	if !exists || meta.ProjectionSchemaVersion != fiddb.ProjectionSchemaVersion {
		return "", false, false, nil
	}
	name := filepath.Base(path)
	var offset int64
	err = conn.QueryRow(`SELECT applied_bytes FROM projection_files WHERE file=?`, name).Scan(&offset)
	if err != nil && err != sql.ErrNoRows {
		return "", false, true, fmt.Errorf("read applied piece offset: %w", err)
	}
	err = conn.QueryRow(`SELECT occurred_date FROM projection_event_ids WHERE file=? ORDER BY line DESC LIMIT 1`, name).Scan(&date)
	if err != nil && err != sql.ErrNoRows {
		return "", false, true, fmt.Errorf("read applied piece date: %w", err)
	}
	found = err == nil
	err = walkPendingFile(path, offset, 0, func(_ int, _ int64, raw []byte) error {
		if len(bytes.TrimSpace(raw)) == 0 {
			return nil
		}
		var event struct {
			OccurredAt time.Time `json:"occurred_at"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			return fmt.Errorf("read pending piece date: %w", err)
		}
		date, found = event.OccurredAt.UTC().Format("2006-01-02"), true
		return nil
	})
	return date, found, true, err
}
