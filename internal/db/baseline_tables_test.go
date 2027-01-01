package db

import (
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func TestLatestSchemaContainsOnlyRetainedTables(t *testing.T) {
	t.Parallel()
	migrator, conn := newTestMigrator(t, filepath.Join(t.TempDir(), "fid.sqlite"), testMigrationsFS(t))
	defer closeMigrator(t, migrator, conn)
	if err := migrator.Up(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"acceptance_criteria", "activity_log", "agent_runs", "automatic_merge_clears", "automatic_merge_intents", "automatic_merge_outcomes", "automatic_merge_stops", "check_files", "check_processes",
		"check_requests", "check_results", "check_starts", "ci_results", "ci_rework_returns", "epic_blocker_exceptions", "epic_check_path_returns", "epic_metadata", "epic_plan_acceptances", "epic_landing_evidence", "epic_landing_reviews", "epic_landing_review_answers", "epic_task_merge_attempts", "epic_task_merge_observations", "epic_runs", "epic_run_withdrawals", "epic_run_reapprovals", "epic_run_repairs", "epic_run_stop_clears", "epic_run_stops", "epic_validation_changes", "epic_validation_results", "finding_closures", "finding_responses", "handoffs", "holds",
		"idempotency_results", "issue_creators", "issue_labels", "issues", "labels", "links", "merge_calls", "merge_holds", "merge_observations", "person_decisions",
		"policy_snapshots", "projection_acceptance_changes", "projection_aggregates", "projection_dates", "projection_epic_work_order", "projection_event_ids", "projection_files", "projection_issue_edits", "projection_legacy_blocker_continuations", "projection_meta", "projection_planned_lanes", "projection_validation", "questions", "referenced_artifacts", "review_claims", "review_posts", "review_rounds", "round_findings", "schema_migrations",
		"usage_sessions", "completions", "default_conflicts", "triage_events", "workflow_states", "workflow_transition_requires", "workflow_transitions", "workflows",
	}
	rows, err := conn.Query(`SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer closeRows(t, rows)
	var got []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		got = append(got, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("latest tables = %v, want only %v", got, want)
	}
	assertIssueColumnsAbsent(t, conn, "issues_enriched", "concerns_raised", "open_concerns_count")
	assertIssueColumnsPresent(t, conn, "issues_enriched", "triage_status", "lane", "revision")
}
