package db

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestBaselineEnforcesWorkflowAndStateForeignKeys(t *testing.T) {
	t.Parallel()

	dbPath := filepath.Join(t.TempDir(), "fid.sqlite")
	if err := MigrateUp(dbPath, testMigrationsFS(t)); err != nil {
		t.Fatalf("MigrateUp() error = %v", err)
	}

	conn, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer closeDB(t, conn)

	if _, err := conn.Exec(`
		INSERT INTO workflows (id, name, applies_to, active)
		VALUES ('custom-test', 'Custom test', 'task', 1)
	`); err != nil {
		t.Fatalf("insert custom workflow: %v", err)
	}
	if _, err := conn.Exec(`
		INSERT INTO workflow_states (workflow_id, state, category, ordinal)
		VALUES ('custom-test', 'review', 'started', 1)
	`); err != nil {
		t.Fatalf("insert custom workflow state: %v", err)
	}

	for _, issue := range []struct {
		name       string
		workflowID string
		status     string
	}{
		{name: "unknown-workflow", workflowID: "missing-workflow", status: "review"},
		{name: "unknown-state", workflowID: "custom-test", status: "missing-state"},
	} {
		t.Run(issue.name, func(t *testing.T) {
			err := execIssueInsert(conn, map[string]any{
				"id":          "FID-" + issue.name,
				"kind":        "task",
				"title":       issue.name,
				"workflow_id": issue.workflowID,
				"status":      issue.status,
			})
			if err == nil {
				t.Fatal("insert error = nil, want foreign key rejection")
			}
		})
	}

	if err := execIssueInsert(conn, map[string]any{
		"id":          "FID-valid-custom-pair",
		"kind":        "task",
		"title":       "Valid custom workflow pair",
		"workflow_id": "custom-test",
		"status":      "review",
	}); err != nil {
		t.Fatalf("insert valid workflow/state pair: %v", err)
	}

	const (
		updatedWorkflowID = "task-default"
		updatedStatus     = "done"
	)
	result, err := conn.Exec(`
		UPDATE issues
		SET workflow_id = ?, status = ?
		WHERE id = 'FID-valid-custom-pair'
	`, updatedWorkflowID, updatedStatus)
	if err != nil {
		t.Fatalf("update valid workflow/state pair: %v", err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		t.Fatalf("valid workflow/state update rows affected: %v", err)
	} else if affected != 1 {
		t.Fatalf("valid workflow/state update rows affected = %d, want 1", affected)
	}
	var gotWorkflowID, gotStatus string
	if err := conn.QueryRow(`
		SELECT workflow_id, status
		FROM issues
		WHERE id = 'FID-valid-custom-pair'
	`).Scan(&gotWorkflowID, &gotStatus); err != nil {
		t.Fatalf("read valid workflow/state update: %v", err)
	}
	if gotWorkflowID != updatedWorkflowID || gotStatus != updatedStatus {
		t.Fatalf(
			"persisted workflow/state = (%q, %q), want (%q, %q)",
			gotWorkflowID,
			gotStatus,
			updatedWorkflowID,
			updatedStatus,
		)
	}

	for _, query := range []string{
		`UPDATE issues SET workflow_id = 'missing-workflow' WHERE id = 'FID-valid-custom-pair'`,
		`UPDATE issues SET status = 'missing-state' WHERE id = 'FID-valid-custom-pair'`,
	} {
		if _, err := conn.Exec(query); err == nil {
			t.Fatalf("Exec(%q) error = nil, want foreign key rejection", query)
		}
	}

	assertIssuesWorkflowChecksReplaced(t, conn)
	assertIssuesAutoIndexes(t, conn)
	assertIssuesWorkflowForeignKeys(t, conn)
	assertForeignKeyCheckClean(t, conn)
}

func assertIssuesWorkflowForeignKeys(t *testing.T, conn *sql.DB) {
	t.Helper()

	type foreignKeyColumn struct{ from, to string }
	columnsByID := make(map[int][]foreignKeyColumn)
	tableByID := make(map[int]string)
	rows, err := conn.Query(`PRAGMA foreign_key_list(issues)`)
	if err != nil {
		t.Fatalf("PRAGMA foreign_key_list(issues): %v", err)
	}
	defer closeRows(t, rows)

	for rows.Next() {
		var id, sequence int
		var table, from, to, onUpdate, onDelete, match string
		if err := rows.Scan(&id, &sequence, &table, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			t.Fatalf("scan issues foreign key: %v", err)
		}
		tableByID[id] = table
		columnsByID[id] = append(columnsByID[id], foreignKeyColumn{from: from, to: to})
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate issues foreign keys: %v", err)
	}

	want := map[string][]foreignKeyColumn{
		"workflows":       {{from: "workflow_id", to: "id"}},
		"workflow_states": {{from: "workflow_id", to: "workflow_id"}, {from: "status", to: "state"}},
	}
	for table, wantColumns := range want {
		found := false
		for id, gotColumns := range columnsByID {
			if tableByID[id] == table && reflect.DeepEqual(gotColumns, wantColumns) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("issues foreign keys = %#v to %#v, want %s %#v", columnsByID, tableByID, table, wantColumns)
		}
	}
}

func assertIssuesWorkflowChecksReplaced(t *testing.T, conn *sql.DB) {
	t.Helper()

	var schemaSQL string
	if err := conn.QueryRow(`SELECT sql FROM sqlite_schema WHERE type = 'table' AND name = 'issues'`).Scan(&schemaSQL); err != nil {
		t.Fatalf("load issues schema: %v", err)
	}
	normalized := strings.ToUpper(strings.Join(strings.Fields(schemaSQL), " "))
	if strings.Contains(normalized, "WORKFLOW_ID =") || strings.Contains(normalized, "STATUS IN (") {
		t.Fatalf("issues schema retains workflow enum CHECK: %s", normalized)
	}
	for _, fragment := range []string{
		"CHECK (kind IN ('epic', 'task', 'subtask'))",
		"CHECK (priority IS NULL OR (priority >= 0 AND priority <= 5))",
		"CHECK (sequence IS NULL OR sequence > 0)",
		"UNIQUE (parent_id, sequence)",
	} {
		if !strings.Contains(strings.Join(strings.Fields(schemaSQL), " "), strings.Join(strings.Fields(fragment), " ")) {
			t.Fatalf("issues schema missing preserved constraint %q: %s", fragment, schemaSQL)
		}
	}
}

func assertIssuesAutoIndexes(t *testing.T, conn *sql.DB) {
	t.Helper()

	rows, err := conn.Query(`PRAGMA index_list(issues)`)
	if err != nil {
		t.Fatalf("PRAGMA index_list(issues): %v", err)
	}
	defer closeRows(t, rows)

	var indexes []string
	for rows.Next() {
		var sequence, unique, partial int
		var name, origin string
		if err := rows.Scan(&sequence, &name, &unique, &origin, &partial); err != nil {
			t.Fatalf("scan issues index list: %v", err)
		}
		columns := issueIndexColumns(t, conn, name)
		if unique == 1 && reflect.DeepEqual(columns, []string{"id"}) && origin == "pk" {
			indexes = append(indexes, "pk")
		}
		if unique == 1 && reflect.DeepEqual(columns, []string{"parent_id", "sequence"}) && origin == "u" {
			indexes = append(indexes, "unique-parent-sequence")
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate issues index list: %v", err)
	}
	sort.Strings(indexes)
	if !reflect.DeepEqual(indexes, []string{"pk", "unique-parent-sequence"}) {
		t.Fatalf("issues structural autoindexes = %#v, want PK and UNIQUE(parent_id, sequence)", indexes)
	}
}

func issueIndexColumns(t *testing.T, conn *sql.DB, index string) []string {
	t.Helper()

	rows, err := conn.Query(`PRAGMA index_info('` + index + `')`)
	if err != nil {
		t.Fatalf("PRAGMA index_info(%q): %v", index, err)
	}
	defer closeRows(t, rows)

	var columns []string
	for rows.Next() {
		var sequence, columnID int
		var name string
		if err := rows.Scan(&sequence, &columnID, &name); err != nil {
			t.Fatalf("scan index info for %q: %v", index, err)
		}
		columns = append(columns, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate index info for %q: %v", index, err)
	}
	return columns
}

func assertForeignKeyCheckClean(t *testing.T, conn *sql.DB) {
	t.Helper()

	rows, err := conn.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatalf("PRAGMA foreign_key_check: %v", err)
	}
	defer closeRows(t, rows)
	if rows.Next() {
		t.Fatal("PRAGMA foreign_key_check returned a violation")
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate foreign_key_check: %v", err)
	}
}
