package issues

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// lastIssueEdit reads the latest dated text edit from projected activity.
// An issue update's recorded field changes distinguish edits from scheduling
// and workflow changes, including older updates with no field details.
func lastIssueEdit(conn *sql.DB, id string) (*string, error) {
	rows, err := conn.Query(`
		SELECT event, occurred_at, details
		FROM activity_log
		WHERE ref_type = 'issue' AND ref_id = ? AND occurred_at IS NOT NULL
		  AND event IN ('issue-updated', 'issue_updated', 'ac-added', 'ac_added')
	`, id)
	if err != nil {
		return nil, fmt.Errorf("query issue %q edits: %w", id, err)
	}
	defer closeIssueRows(rows)

	var latest time.Time
	var editedAt *string
	for rows.Next() {
		var event, stamp string
		var details sql.NullString
		if err := rows.Scan(&event, &stamp, &details); err != nil {
			return nil, fmt.Errorf("scan issue %q edit: %w", id, err)
		}
		if (event == "issue-updated" || event == "issue_updated") && !containsTextEdit(details.String) {
			continue
		}
		at, err := time.Parse(time.RFC3339, stamp)
		if err == nil && (editedAt == nil || at.After(latest)) {
			latest, editedAt = at, &stamp
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate issue %q edits: %w", id, err)
	}
	return editedAt, nil
}

func containsTextEdit(details string) bool {
	var update struct {
		Changes []struct {
			Field string `json:"field"`
		} `json:"changes"`
	}
	if err := json.Unmarshal([]byte(details), &update); err != nil {
		// Historical activity may not record the changed fields.
		return false
	}
	for _, change := range update.Changes {
		switch change.Field {
		case "title", "summary", "lane", "spec_md_path":
			return true
		}
	}
	return false
}
