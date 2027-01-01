package journal

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
)

func TestPreBaselineProjectionRebuildsFromJournal(t *testing.T) {
	t.Parallel()
	for _, version := range []int{44, 45} {
		t.Run(strconv.Itoa(version), func(t *testing.T) {
			t.Parallel()
			root := newReplayWorkspace(t)
			ledger := config.LedgerDir(root)
			path := filepath.Join(ledger, "fid.sqlite")
			raw, err := os.ReadFile(filepath.Join("testdata", "projection-"+strconv.Itoa(version)+".sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			conn, err := fiddb.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			meta, exists, err := fiddb.ReadProjectionMeta(conn)
			if err != nil || !exists || meta.ProjectionSchemaVersion != version-19 {
				t.Fatalf("historical meta = %+v/%v/%v", meta, exists, err)
			}
			var stored int
			if err := conn.QueryRow(`SELECT version FROM schema_migrations`).Scan(&stored); err != nil || stored != version {
				t.Fatalf("historical migration=%d/%v", stored, err)
			}
			installBaselineArchiveJournal(t, ledger, version, meta.JournalFile)
			inspection, err := inspectJournalTracked(filepath.Join(ledger, "journal"), meta.JournalFile, meta.JournalOffset, nil)
			if err != nil || !inspection.checkpointSeen || meta.LastEventID != inspection.checkpoint.EventID || meta.LastEventHash != inspection.checkpoint.EventHash || meta.JournalOffset != inspection.tail.Offset {
				t.Fatalf("fixture checkpoint does not match journal: %+v/%v", inspection, err)
			}
			// Migration 50 appends a nullable summary; these older Events
			// have no summary and every pre-existing value must compare equal.
			before := currentProjectionSnapshot(t, conn)
			before["issues"][0] = strings.Replace(before["issues"][0], "kind = 'task')),", "kind = 'task')), summary TEXT,", 1)
			for index := 1; index < len(before["issues"]); index++ {
				before["issues"][index] = strings.TrimSuffix(before["issues"][index], "]") + `,{"Type":"null","Value":""}]`
			}
			if _, err := conn.Exec(`CREATE TABLE pre_baseline_only (n INTEGER)`); err != nil {
				t.Fatal(err)
			}
			closeProjectDB(t, conn)
			result, err := EnsureProjectionFresh(root, testProjectMigrationsFS(t))
			if err != nil || result.Decision != fiddb.ProjectionRebuild || result.ReplayStats.EventsReplayed != 3 {
				t.Fatalf("refresh = %+v/%v, want rebuild of all 3 Events", result, err)
			}
			conn, err = fiddb.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			after := currentProjectionSnapshot(t, conn)
			if version == 44 {
				for _, table := range []string{"epic_validation_changes", "epic_validation_results", "epic_plan_acceptances"} {
					// Added in migration 45: expect the current schema and no rows.
					before[table] = []string{after[table][0]}
				}
			}
			// Migration 55 appends a before-landing default. The legacy
			// projection fixtures contain no validation rows.
			if len(before["epic_validation_changes"]) != 1 || len(after["epic_validation_changes"]) != 1 {
				t.Fatal("expected empty historical validation table")
			}
			before["epic_validation_changes"][0] = after["epic_validation_changes"][0]
			// Migration 52 expands the answer CHECK constraints; retain every row.
			before["person_decisions"][0] = after["person_decisions"][0]
			// These historical Events predate automatic merges, hand-off lane
			// raises, CI returns, full-plan blocker exceptions and pre-approved runs,
			// and have no historical blocker start. The new tables are empty.
			for _, table := range []string{"automatic_merge_intents", "automatic_merge_outcomes", "automatic_merge_clears", "automatic_merge_stops", "ci_rework_returns", "projection_planned_lanes", "epic_blocker_exceptions", "projection_legacy_blocker_continuations", "epic_runs", "epic_run_withdrawals", "epic_run_reapprovals", "epic_run_repairs", "epic_landing_evidence", "epic_landing_reviews", "epic_landing_review_answers", "epic_task_merge_attempts", "epic_task_merge_observations", "epic_run_stops", "epic_run_stop_clears", "epic_check_path_returns"} {
				if len(after[table]) != 1 {
					t.Fatalf("historical Events populated %s: %v", table, after[table])
				}
				before[table] = []string{after[table][0]}
			}
			// Migration 61 adds exactly one workflow state and one transition.
			// Retain the old schema and all previous rows in primary-key order.
			before["workflow_states"] = slices.Insert(before["workflow_states"], 11,
				`[{"Type":"text","Value":"dGFzay1kZWZhdWx0"},{"Type":"text","Value":"aW5fZXBpYw=="},{"Type":"text","Value":"c3RhcnRlZA=="},{"Type":"integer","Value":"6"}]`)
			before["workflow_transitions"] = slices.Insert(before["workflow_transitions"], 16,
				`[{"Type":"text","Value":"dGFzay1kZWZhdWx0"},{"Type":"text","Value":"aW5fcmV2aWV3"},{"Type":"text","Value":"aW5fZXBpYw=="}]`)
			var admissionCount int
			if err := conn.QueryRow(`SELECT count(*) FROM projection_event_ids`).Scan(&admissionCount); err != nil || admissionCount != 3 {
				t.Fatalf("rebuilt admission records = %d/%v", admissionCount, err)
			}
			for _, table := range []string{"projection_event_ids", "projection_aggregates", "projection_dates", "projection_issue_edits", "projection_epic_work_order", "projection_acceptance_changes"} {
				// Historical caches predate these derived indexes. All
				// their rows must match the independent fresh rebuild below.
				before[table] = after[table]
			}
			assertJournalFileRecords(t, conn, ledger)
			if err := ValidateProjectionBuild(conn); err != nil {
				t.Fatal(err)
			}
			closeProjectDB(t, conn)
			if _, exists := after["pre_baseline_only"]; exists {
				t.Fatal("projection migrated in place instead of being replaced")
			}
			for _, table := range []string{"schema_migrations", "projection_meta", "projection_files", "projection_validation"} {
				delete(before, table)
				delete(after, table)
			}
			if !reflect.DeepEqual(before, after) {
				for table := range before {
					if !reflect.DeepEqual(before[table], after[table]) {
						t.Errorf("historical table %s: before=%v after=%v", table, before[table], after[table])
					}
				}
				t.Fatal("historical rows changed during baseline rebuild")
			}
			if _, err := RebuildWorkspace(root, testProjectMigrationsFS(t)); err != nil {
				t.Fatal(err)
			}
			conn, err = fiddb.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer closeProjectDB(t, conn)
			fresh := currentProjectionSnapshot(t, conn)
			assertJournalFileRecords(t, conn, ledger)
			if err := ValidateProjectionBuild(conn); err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"schema_migrations", "projection_meta", "projection_files", "projection_validation"} {
				delete(fresh, table)
			}
			if !reflect.DeepEqual(after, fresh) {
				t.Fatal("automatic rebuild differs from fresh rebuild")
			}
			meta, exists, err = fiddb.ReadProjectionMeta(conn)
			if err != nil || !exists || meta.ProjectionSchemaVersion != fiddb.ProjectionSchemaVersion {
				t.Fatalf("rebuilt meta = %+v/%v/%v", meta, exists, err)
			}
			if err := conn.QueryRow(`SELECT version FROM schema_migrations`).Scan(&stored); err != nil || stored != fiddb.ActiveMigrationVersion {
				t.Fatalf("rebuilt migration=%d/%v", stored, err)
			}
			again, err := EnsureProjectionFresh(root, testProjectMigrationsFS(t))
			if err != nil || again.Decision != fiddb.ProjectionFresh {
				t.Fatalf("second refresh = %+v/%v", again, err)
			}
		})
	}
}

func installBaselineArchiveJournal(t *testing.T, ledger string, version int, name string) {
	t.Helper()
	reader, err := zip.OpenReader(filepath.Join("..", "backup", "testdata", "schema-"+strconv.Itoa(version)+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	for _, file := range reader.File {
		if !strings.HasPrefix(file.Name, "journal/") {
			continue
		}
		input, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(input)
		if err != nil {
			t.Fatal(err)
		}
		if err := input.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ledger, "journal", name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
