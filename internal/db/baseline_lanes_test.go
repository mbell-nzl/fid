package db

import (
	"path/filepath"
	"testing"
)

func TestBaselinePreservesAllowedStatesAndConstrainsTaskLanes(t *testing.T) {
	t.Parallel()
	migrator, conn := newTestMigrator(t, filepath.Join(t.TempDir(), "fid.sqlite"), testMigrationsFS(t))
	defer closeMigrator(t, migrator, conn)
	if err := migrator.Migrate(ActiveMigrationVersion); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO issues(id,kind,title,workflow_id,status,created_at,updated_at) VALUES('E','epic','Epic','epic-default','in_progress','2026-11-14T00:00:00Z','2026-11-14T00:00:00Z')`,
		`INSERT INTO issues(id,kind,title,workflow_id,status,created_at,updated_at) VALUES('T','task','Task','task-default','todo','2026-11-14T00:00:00Z','2026-11-14T00:00:00Z')`,
		`INSERT INTO issues(id,kind,parent_id,title,workflow_id,status,created_at,updated_at) VALUES('S','subtask','T','Subtask','subtask-default','todo','2026-11-14T00:00:00Z','2026-11-14T00:00:00Z')`,
	} {
		if _, err := conn.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := conn.QueryRow(`SELECT count(*) FROM issues WHERE lane IS NULL`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("default null lanes = %d, %v", n, err)
	}
	for _, row := range []struct {
		kind  string
		lane  any
		valid bool
	}{
		{"T", "routine", true}, {"T", "standard", true}, {"T", "assured", true}, {"T", nil, true}, {"E", "standard", false}, {"S", "routine", false}, {"T", "urgent", false}, {"T", "Standard", false},
	} {
		_, err := conn.Exec(`UPDATE issues SET lane=? WHERE id=?`, row.lane, row.kind)
		if (err == nil) != row.valid {
			t.Fatalf("lane %v on %s = %v", row.lane, row.kind, err)
		}
	}
	for _, row := range []struct {
		id, state string
		valid     bool
	}{
		{"T", "in_review", true}, {"T", "dev_complete", false}, {"T", "qa_pass", false}, {"E", "done", true}, {"E", "wrapped", false}, {"E", "closed", false}, {"S", "in_progress", true}, {"S", "done", true},
	} {
		_, err := conn.Exec(`UPDATE issues SET status=? WHERE id=?`, row.state, row.id)
		if (err == nil) != row.valid {
			t.Fatalf("state %s on %s = %v", row.state, row.id, err)
		}
	}
}
