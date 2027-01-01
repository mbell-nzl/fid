package db

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
)

type baselineState struct {
	Schema  map[string]string
	Rows    map[string][]string
	Pragmas map[string]string
}

func TestBaselineMatchesMigration45Golden(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/migration45.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var want baselineState
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "baseline.sqlite")
	if err := MigrateUp(path, baselineMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	conn, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB(t, conn)
	got := snapshotBaseline(t, conn)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("baseline differs from migration 45 golden: schema=%v rows=%v pragmas=%v", reflect.DeepEqual(got.Schema, want.Schema), reflect.DeepEqual(got.Rows, want.Rows), reflect.DeepEqual(got.Pragmas, want.Pragmas))
	}
	entries, err := fs.Glob(testMigrationsFS(t), "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(entries, []string{"0046_baseline.down.sql", "0046_baseline.up.sql", "0047_applied_journal_files.down.sql", "0047_applied_journal_files.up.sql", "0048_projection_admission.down.sql", "0048_projection_admission.up.sql", "0049_automatic_merges.down.sql", "0049_automatic_merges.up.sql", "0050_issue_summary.down.sql", "0050_issue_summary.up.sql", "0051_projection_issue_edits.down.sql", "0051_projection_issue_edits.up.sql", "0052_delegated_answers.down.sql", "0052_delegated_answers.up.sql", "0053_epic_plan_binding.down.sql", "0053_epic_plan_binding.up.sql", "0054_merge_attempts.down.sql", "0054_merge_attempts.up.sql", "0055_validation_timing.down.sql", "0055_validation_timing.up.sql", "0056_epic_runs.down.sql", "0056_epic_runs.up.sql", "0057_ci_rework.down.sql", "0057_ci_rework.up.sql", "0058_epic_run_reapprovals.down.sql", "0058_epic_run_reapprovals.up.sql", "0059_epic_work_order.down.sql", "0059_epic_work_order.up.sql", "0060_task_acceptance_changes.down.sql", "0060_task_acceptance_changes.up.sql", "0061_epic_task_merges.down.sql", "0061_epic_task_merges.up.sql", "0062_epic_landing_reviews.down.sql", "0062_epic_landing_reviews.up.sql", "0063_epic_updates.down.sql", "0063_epic_updates.up.sql", "0064_epic_run_stops.down.sql", "0064_epic_run_stops.up.sql", "0065_epic_landing_evidence.down.sql", "0065_epic_landing_evidence.up.sql", "0066_epic_landing_review_binding.down.sql", "0066_epic_landing_review_binding.up.sql"}) {
		t.Errorf("migrations = %v, want baseline 46 and migrations 47 through 66", entries)
	}
	var version int
	var dirty bool
	if err := conn.QueryRow(`SELECT version,dirty FROM schema_migrations`).Scan(&version, &dirty); err != nil {
		t.Fatal(err)
	}
	if version != 46 || dirty || ActiveMigrationVersion != 66 || ProjectionSchemaVersion != 49 {
		t.Errorf("baseline/cache = %d/%d (active %d, dirty %v), want baseline 46, active/cache 66/49", version, ProjectionSchemaVersion, ActiveMigrationVersion, dirty)
	}
	assertForeignKeyCheckClean(t, conn)
	assertIntegrityCheckClean(t, conn)
}

func snapshotBaseline(t *testing.T, conn *sql.DB) baselineState {
	t.Helper()
	state := baselineState{Schema: map[string]string{}, Rows: map[string][]string{}, Pragmas: map[string]string{}}
	rows, err := conn.Query(`SELECT type,name,coalesce(sql,'') FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' AND tbl_name!='schema_migrations' ORDER BY type,name`)
	if err != nil {
		t.Fatal(err)
	}
	tables := []string{}
	for rows.Next() {
		var kind, name, definition string
		if err := rows.Scan(&kind, &name, &definition); err != nil {
			t.Fatal(err)
		}
		state.Schema[kind+":"+name] = strings.Join(strings.Fields(definition), " ")
		if kind == "table" {
			tables = append(tables, name)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		state.Rows[table] = baselineTableRows(t, conn, table)
	}
	for _, pragma := range []string{"foreign_keys", "recursive_triggers", "busy_timeout", "synchronous", "journal_mode", "auto_vacuum", "encoding", "user_version", "application_id"} {
		var value string
		if err := conn.QueryRow("PRAGMA " + pragma).Scan(&value); err != nil {
			t.Fatal(err)
		}
		state.Pragmas[pragma] = value
	}
	return state
}

func baselineTableRows(t *testing.T, conn *sql.DB, table string) []string {
	t.Helper()
	rows, err := conn.Query(`SELECT * FROM "` + table + `"`)
	if err != nil {
		t.Fatal(err)
	}
	defer closeRows(t, rows)
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	result := []string{}
	for rows.Next() {
		values, pointers := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(values)
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, string(data))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(result)
	return result
}

func TestBaselineDownDropsEveryObjectAndRecreatesGolden(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "projection.sqlite")
	if err := MigrateUp(path, testMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	if err := MigrateDown(path, testMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	conn, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB(t, conn)
	empty := snapshotBaseline(t, conn)
	if len(empty.Schema) != 0 || len(empty.Rows) != 0 {
		t.Fatalf("down retained objects: %v", empty.Schema)
	}
	if err := MigrateUp(path, baselineMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("testdata/migration45.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var want baselineState
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snapshotBaseline(t, conn), want) {
		t.Fatal("up after down differs from old chain golden")
	}
}

// Keep the pre-squash golden pinned to the baseline, even after later migrations.
func baselineMigrationsFS(t *testing.T) fs.FS {
	t.Helper()
	files := fstest.MapFS{}
	for _, name := range []string{"0046_baseline.up.sql", "0046_baseline.down.sql"} {
		data, err := fs.ReadFile(testMigrationsFS(t), name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = &fstest.MapFile{Data: data}
	}
	return files
}
