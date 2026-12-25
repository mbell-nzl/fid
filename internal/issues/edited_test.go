package issues

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/bootstrap"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
)

func TestIssueDetailTracksTextEditsThroughRebuild(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	migrations := testIssueMigrationsFS(t)
	createdAt := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return createdAt }
	if _, err := bootstrap.InitializeWorkspace(bootstrap.InitOptions{WorkspaceRoot: root, MigrationsFS: migrations, Clock: clock}); err != nil {
		t.Fatal(err)
	}
	created, err := Create(CreateOptions{WorkspaceRoot: root, MigrationsFS: migrations, Kind: "task",
		Title: "Original title", Actor: "human:mark", IdempotencyKey: "create-dates", Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	options := GetOptions{WorkspaceRoot: root, MigrationsFS: migrations, ID: created.ID}
	assertEditedAt(t, options, nil)
	at := createdAt
	var want any
	for _, change := range []struct {
		update UpdateOptions
		edits  bool
	}{
		{UpdateOptions{Priority: intPointer(2)}, false},
		{UpdateOptions{Title: stringPointer("Changed title")}, true},
		{UpdateOptions{Priority: intPointer(1)}, false},
		{UpdateOptions{Summary: stringPointer("A short explanation")}, true},
		{UpdateOptions{ClearSummary: true}, true},
		{UpdateOptions{SpecMDPath: stringPointer("docs/brief.md")}, true},
		{UpdateOptions{ClearSpecMD: true}, true},
		{UpdateOptions{Lane: stringPointer("standard"), Priority: intPointer(3)}, true},
	} {
		at = at.Add(24 * time.Hour)
		update := change.update
		update.WorkspaceRoot, update.MigrationsFS, update.ID = root, migrations, created.ID
		update.Actor, update.IdempotencyKey = "human:mark", testIdempotencyKey()
		update.now = func() time.Time { return at }
		if _, err := Update(update); err != nil {
			t.Fatal(err)
		}
		if change.edits {
			want = at.Format(time.RFC3339)
		}
		assertEditedAt(t, options, want)
	}
	criterion, err := AddAcceptanceCriterion(AddAcceptanceCriterionOptions{WorkspaceRoot: root, MigrationsFS: migrations,
		IssueID: created.ID, Text: "The changed behavior is observable", Ordinal: 1, Actor: "human:mark", IdempotencyKey: "criterion-dates"})
	if err != nil {
		t.Fatal(err)
	}
	criterionAt, err := time.Parse(time.RFC3339, criterion.OccurredAt)
	if err != nil {
		t.Fatal(err)
	}
	want = criterionAt.Format(time.RFC3339)
	assertEditedAt(t, options, want)
	// Cancellation changes updated_at after the last edit.
	cancelAt := criterionAt.Add(time.Minute).Truncate(time.Second)
	if _, err := Transition(TransitionOptions{WorkspaceRoot: root, MigrationsFS: migrations, ID: created.ID,
		Actor: "human:mark", IdempotencyKey: "cancel-dates", ToState: "cancelled", Reason: "Test dates", now: func() time.Time { return cancelAt }}); err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, want)
	if _, err := journal.RebuildWorkspace(root, migrations); err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, want)
}

func assertEditedAt(t *testing.T, options GetOptions, want any) {
	t.Helper()
	detail, err := ReadIssueDetail(options)
	if err != nil {
		t.Fatal(err)
	}
	view, err := ReadIssueView(options)
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range []IssueDetail{detail, view.Issue} {
		raw, err := json.Marshal(issue)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		if got, ok := fields["edited_at"]; !ok || got != want {
			t.Errorf("edited_at = %v (present %t), want %v; issue = %s", got, ok, want, raw)
		}
	}
}

func TestIssueDetailIgnoresUndatedAndUndetailedHistory(t *testing.T) {
	t.Parallel()
	root := viewWork(t)
	conn := openIssueDB(t, filepath.Join(config.LedgerDir(root), config.DatabaseFileName))
	defer closeIssueTestDB(t, conn)
	for _, row := range []struct {
		id, issue, event string
		at, details      any
	}{
		{"ACT-1", "T1", "issue_updated", "2026-06-02T00:00:00Z", nil},
		{"ACT-2", "T1", "issue-updated", "2026-06-03T00:00:00Z", `{"changes":[{"field":"priority","from":1,"to":2}]}`},
		{"ACT-3", "T1", "issue-updated", nil, `{"changes":[{"field":"title","from":"a","to":"b"}]}`},
		{"ACT-4", "T1", "status-changed", "2026-06-04T00:00:00Z", nil},
		{"ACT-5", "T2", "issue-updated", "2026-06-05T00:00:00Z", `{"changes":[{"field":"title","from":"a","to":"b"}]}`},
	} {
		if _, err := conn.Exec(`INSERT INTO activity_log(id, journal_event_id, ref_type, ref_id, event, occurred_at, details)
			VALUES (?, 'EVT-legacy', 'issue', ?, ?, ?, ?)`, row.id, row.issue, row.event, row.at, row.details); err != nil {
			t.Fatal(err)
		}
	}
	options := GetOptions{WorkspaceRoot: root, MigrationsFS: testIssueMigrationsFS(t), ID: "T1"}
	assertEditedAt(t, options, nil)
	if _, err := conn.Exec(`INSERT INTO activity_log(id, journal_event_id, ref_type, ref_id, event, occurred_at, details)
		VALUES ('ACT-6', 'EVT-legacy', 'issue', 'T1', 'issue_updated', '2026-06-01T00:00:00Z', '{"changes":[{"field":"title","from":"a","to":"b"}]}')`); err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, "2026-06-01T00:00:00Z")
}
