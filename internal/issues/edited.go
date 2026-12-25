package issues

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/mbell-nzl/fid/internal/journal"
)

const issueEditQuery = `
		SELECT a.occurred_at, a.event, a.details
		FROM activity_log a
		WHERE a.ref_type = 'issue' AND a.ref_id = ? AND a.occurred_at IS NOT NULL
		  AND a.event IN ('issue-updated', 'issue_updated', 'ac-added', 'ac_added')
		  AND NOT EXISTS (SELECT 1 FROM projection_issue_edits e
		                  WHERE e.issue_id = a.ref_id AND e.event_id = a.journal_event_id)
		UNION ALL
		SELECT occurred_at, NULL, NULL FROM projection_issue_edits WHERE issue_id = ? AND occurred_at IS NOT NULL
	`

// lastIssueEdit combines exact Event times with older activity that is the
// only available record of an edit. The projection includes null dates for
// classified current activity so it cannot be mistaken for legacy evidence.
// Compare instants because RFC3339 permits offsets and fractional seconds.
func lastIssueEdit(conn *sql.DB, id string) (*string, error) {
	rows, err := conn.Query(issueEditQuery, id, id)
	if err != nil {
		return nil, fmt.Errorf("query issue %q edits: %w", id, err)
	}
	defer closeIssueRows(rows)

	var latest time.Time
	var editedAt *string
	for rows.Next() {
		var stamp string
		var event, details sql.NullString
		if err := rows.Scan(&stamp, &event, &details); err != nil {
			return nil, fmt.Errorf("scan issue %q edit: %w", id, err)
		}
		if event.Valid && !journal.IsIssueEditActivity(event.String, details.String) {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err == nil && (editedAt == nil || at.After(latest)) {
			latest, editedAt = at, &stamp
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate issue %q edits: %w", id, err)
	}
	return editedAt, nil
}
