package journal

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// projectIssueEdit records an edit's original Event time within the same
// transaction as its Effects. It is called before each Effect so even older
// field updates without a captured prior can be compared to the existing row.
// For current activity, a null date records that the Event was classified
// from its Effects and made no qualifying edit.
func projectIssueEdit(tx *sql.Tx, event Event, effect Effect) error {
	id, stamp, err := issueEditFact(tx, event, effect)
	if err != nil || id == "" {
		return err
	}
	// Archive semantic validation also projects into older trusted schemas.
	var installed bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='projection_issue_edits')`).Scan(&installed); err != nil || !installed {
		return err
	}
	_, err = tx.Exec(`INSERT INTO projection_issue_edits(issue_id,event_id,occurred_at) VALUES(?,?,?)
		ON CONFLICT(issue_id,event_id) DO NOTHING`,
		id, event.EventID, stamp)
	if err != nil {
		return fmt.Errorf("project issue edit %q: %w", event.EventID, err)
	}
	return nil
}

func issueEditFact(tx *sql.Tx, event Event, effect Effect) (string, any, error) {
	if event.IsV2() && effect.Table == "activity_log" && effect.Op == "activity" {
		// Admission binds current activity to its Event and Issue. Its
		// description cannot override the scalar or criterion Effects. Those
		// precede activity in the current grammar, so a positive date wins.
		id, _ := effect.Values["ref_id"].(string)
		return id, nil, nil
	}
	switch event.EventType {
	case "issue.updated", "issue.ac-added", "issue.ac_added":
	default:
		// An Event importing historical activity can have a different date
		// from the edit itself. The activity row supplies that date.
		return "", nil, nil
	}
	if event.OccurredAt.IsZero() {
		return "", nil, nil
	}
	id, err := issueEditSubject(tx, event, effect)
	return id, event.OccurredAt.UTC().Format(time.RFC3339Nano), err
}

func issueEditSubject(tx *sql.Tx, event Event, effect Effect) (string, error) {
	switch {
	case event.EventType == "issue.updated" && effect.Table == "issues" && effect.Op == "update":
		return editedIssueRow(tx, effect)
	case (event.EventType == "issue.ac-added" || event.EventType == "issue.ac_added") && effect.Table == "acceptance_criteria" && effect.Op == "insert":
		row, err := mergeEffectValues(effect.PK, effect.Values)
		id, _ := row["issue_id"].(string)
		return id, err
	case !event.IsV2() && effect.Table == "activity_log" && effect.Op == "activity":
		// Some older Events only describe an edit in their activity details.
		row, err := mergeEffectValues(effect.PK, effect.Values)
		if err != nil || row["ref_type"] != "issue" || row["journal_event_id"] != event.EventID {
			return "", err
		}
		details, err := serializeActivityDetails(row["details"])
		if err != nil {
			return "", err
		}
		name, _ := row["event"].(string)
		raw, _ := details.(string)
		if IsIssueEditActivity(name, raw) {
			id, _ := row["ref_id"].(string)
			return id, nil
		}
	}
	return "", nil
}

func editedIssueRow(tx *sql.Tx, effect Effect) (string, error) {
	columns := []string{"id"}
	for field := range effect.Values {
		if issueEditField(field) {
			columns = append(columns, field)
		}
	}
	if len(columns) == 1 {
		return "", nil
	}
	before, found, err := readCurrentValues(tx, "issues", effect.PK, columns)
	if err != nil || !found {
		return "", err
	}
	for _, field := range columns[1:] {
		if !currentValuesEqual(before[field], effect.Values[field]) {
			id, _ := before["id"].(string)
			return id, nil
		}
	}
	return "", nil
}

func issueEditField(field string) bool {
	switch field {
	case "title", "summary", "lane", "spec_md_path":
		return true
	}
	return false
}

// IsIssueEditActivity identifies the historical activity spellings and field
// details that establish an edit, including activity with no Event timestamp.
func IsIssueEditActivity(name, details string) bool {
	switch name {
	case "ac-added", "ac_added":
		return true
	case "issue-updated", "issue_updated":
		var update struct {
			Field   string `json:"field"`
			Changes []struct {
				Field string `json:"field"`
			} `json:"changes"`
		}
		if err := json.Unmarshal([]byte(details), &update); err != nil {
			return false
		}
		if issueEditField(update.Field) {
			return true
		}
		for _, change := range update.Changes {
			if issueEditField(change.Field) {
				return true
			}
		}
	}
	return false
}
