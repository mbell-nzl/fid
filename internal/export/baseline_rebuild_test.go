package export

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
)

// The old binary's public CLI journeys produced both the archive and these
// rows before the squash. No current migration or projector generated want.
func TestBaselineRebuildMatchesPreSquashJourneyRows(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/real-shaped-45.rows.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string][]string
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	// Only projection bookkeeping changes: migration/cache versions and the
	// imported journal checkpoint (archive chunk names replace writer filenames).
	delete(want, "schema_migrations")
	delete(want, "projection_meta")
	// Later migrations add tables this historical journey does not populate.
	for _, table := range []string{"epic_check_path_returns", "epic_run_stops", "epic_run_stop_clears", "epic_landing_evidence", "epic_landing_reviews", "epic_landing_review_answers", "epic_task_merge_attempts", "epic_task_merge_observations", "epic_runs", "epic_run_withdrawals", "epic_run_reapprovals", "epic_run_repairs", "automatic_merge_intents", "automatic_merge_outcomes", "automatic_merge_clears", "automatic_merge_stops", "ci_rework_returns", "projection_planned_lanes", "epic_blocker_exceptions", "projection_legacy_blocker_continuations"} {
		want[table] = []string{}
	}
	// Migration 50 appends a nullable column. Keep the old fixture and
	// compare every earlier value together with the expected NULL summary.
	for index, row := range want["issues"] {
		want["issues"][index] = strings.TrimSuffix(row, "]") + ",null]"
	}
	// Migration 55 adds a before-landing default to each historical revision.
	for index, row := range want["epic_validation_changes"] {
		want["epic_validation_changes"][index] = strings.TrimSuffix(row, "]") + `,""]`
	}
	// Migration 61 installs the new workflow state and its edges. Historical
	// task rows and all their receipts still compare to the original fixture.
	want["workflow_states"] = append(want["workflow_states"], `["task-default","in_epic","started",6]`)
	want["workflow_transitions"] = append(want["workflow_transitions"], `["task-default","in_review","in_epic"]`)
	sort.Strings(want["workflow_states"])
	sort.Strings(want["workflow_transitions"])
	root := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	result, err := Import(ImportOptions{ArchivePath: "testdata/real-shaped-45.zip", RepositoryRoot: root, MigrationsFS: testMigrationsFS(t), IdempotencyKey: "baseline-journey"})
	if err != nil || result.EventCount != 80 {
		t.Fatalf("historical import = %+v/%v", result, err)
	}
	path := config.WorkspacePathsForRoot(root).DatabasePath
	assertBaselineJourneyRows(t, path, want)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	stats, err := journal.RebuildWorkspace(root, testMigrationsFS(t))
	if err != nil || stats.EventsReplayed != 80 {
		t.Fatalf("fresh rebuild = %+v/%v", stats, err)
	}
	assertBaselineJourneyRows(t, path, want)
	replayPath := filepath.Join(t.TempDir(), "replay.sqlite")
	if err := fiddb.MigrateUp(replayPath, testMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	replay, err := fiddb.Open(replayPath)
	if err != nil {
		t.Fatal(err)
	}
	stats, err = journal.ReplayJournal(replay, filepath.Join(config.LedgerDir(root), "journal"), nil)
	if err != nil || stats.EventsReplayed != 80 {
		t.Fatalf("replay = %+v/%v", stats, err)
	}
	if err := replay.Close(); err != nil {
		t.Fatal(err)
	}
	assertBaselineJourneyRows(t, replayPath, want)
	// Down also has to dismantle a populated projection, including interlinked
	// hand-off, review, decision and workflow rows.
	if err := fiddb.MigrateDown(replayPath, testMigrationsFS(t)); err != nil {
		t.Fatalf("populated baseline down: %v", err)
	}
	emptied, err := fiddb.Open(replayPath)
	if err != nil {
		t.Fatal(err)
	}
	var remaining int
	err = emptied.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' AND tbl_name!='schema_migrations'`).Scan(&remaining)
	if closeErr := emptied.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil || remaining != 0 {
		t.Fatalf("baseline down left %d objects: %v", remaining, err)
	}
	total := 0
	for _, rows := range want {
		total += len(rows)
	}
	t.Logf("%d tables / %d rows match migration 45 after import, fresh rebuild and replay; 80 Events / 49 families", len(want), total)
}

func assertBaselineJourneyRows(t *testing.T, path string, want map[string][]string) {
	t.Helper()
	conn, err := fiddb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	tables, err := loadSemanticTables(conn)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for table := range tables {
		got[table] = baselineJourneyTableRows(t, conn, table)
	}
	if len(got) != len(want) {
		t.Errorf("table inventory = %d, want %d", len(got), len(want))
	}
	for table, rows := range want {
		if !reflect.DeepEqual(got[table], rows) {
			t.Errorf("%s rows differ: got %v, want %v", table, got[table], rows)
		}
	}
	var version int
	if err := conn.QueryRow(`SELECT version FROM schema_migrations`).Scan(&version); err != nil || version != fiddb.ActiveMigrationVersion {
		t.Fatalf("migration = %d/%v", version, err)
	}
	meta, exists, err := fiddb.ReadProjectionMeta(conn)
	if err != nil || !exists || meta.ProjectionSchemaVersion != fiddb.ProjectionSchemaVersion || meta.ReplayStatus != fiddb.ReplayStatusClean {
		t.Fatalf("projection meta = %+v/%v/%v", meta, exists, err)
	}
}

func baselineJourneyTableRows(t *testing.T, conn *sql.DB, table string) []string {
	t.Helper()
	rows, err := conn.Query(`SELECT * FROM "` + table + `"`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	result := []string{}
	for rows.Next() {
		values, pointers := make([]any, len(cols)), make([]any, len(cols))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(values)
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, string(raw))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(result)
	return result
}
