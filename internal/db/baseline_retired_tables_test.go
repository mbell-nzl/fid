package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestLatestSchemaHasNoV1JudgmentTables(t *testing.T) {
	t.Parallel()
	migrator, conn := newTestMigrator(t, filepath.Join(t.TempDir(), "fid.sqlite"), testMigrationsFS(t))
	defer closeMigrator(t, migrator, conn)
	if err := migrator.Migrate(ActiveMigrationVersion); err != nil {
		t.Fatalf("migrate latest: %v", err)
	}
	for _, name := range []string{"task_completions", "ac_verifications", "requirements", "decisions", "judgment_concerns", "concerns", "requirement_refs", "decision_refs"} {
		if _, exists := schemaObjectSQL(t, conn, "table", name); exists {
			t.Errorf("removed V1 table %q survives latest schema", name)
		}
	}
	var count int
	for _, object := range []struct{ kind, name string }{
		{"index", "idx_concerns_issue_status"}, {"index", "judgment_concerns_by_subject"},
		{"trigger", "decisions_epic_kind_guard_insert"}, {"trigger", "task_completions_issue_kind_guard_insert"},
	} {
		if _, exists := schemaObjectSQL(t, conn, object.kind, object.name); exists {
			t.Errorf("removed %s %q survives latest schema", object.kind, object.name)
		}
	}
	for _, object := range []struct{ table, column string }{
		{"agent_runs", "completion_id"}, {"concerns", "completion_id"}, {"requirement_refs", "last_synced_hash"},
	} {
		if baselineHasColumn(t, conn, object.table, object.column) {
			t.Errorf("removed column %s.%s survives latest schema", object.table, object.column)
		}
	}
	for _, rule := range []string{"all_acs_verified", "has_completion_report", "concerns_addressed"} {
		if err := conn.QueryRow(`SELECT COUNT(*) FROM workflow_transition_requires WHERE rule=?`, rule).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("removed transition rule %q has %d rows", rule, count)
		}
	}
	for _, name := range []string{"issues_enriched", "links_endpoint_scope_guard_insert", "links_from_ref_integrity_guard_insert", "links_to_ref_integrity_guard_insert", "links_relation_compatibility_guard_insert", "activity_log_ref_integrity_guard_insert"} {
		kind := "trigger"
		switch name {
		case "issues_enriched":
			kind = "view"
		case "concerns_by_subject_status":
			kind = "index"
		}
		if _, exists := schemaObjectSQL(t, conn, kind, name); !exists {
			t.Errorf("required %s %q is missing", kind, name)
		}
	}
}

func baselineHasColumn(t *testing.T, conn *sql.DB, table, column string) bool {
	t.Helper()
	var count int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, table, column).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count != 0
}
