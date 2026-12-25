package issues

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	// Event times retain fractions of a second that activity times omit.
	at := createdAt.Add(246913578 * time.Nanosecond)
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
		result, err := Update(update)
		if err != nil {
			t.Fatal(err)
		}
		if change.edits {
			want = at.Format(time.RFC3339Nano)
			if result.OccurredAt != want {
				t.Fatalf("update receipt time = %s, want %s", result.OccurredAt, want)
			}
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
	want = criterion.OccurredAt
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

func TestIssueDetailUsesCurrentEffectsOverActivity(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	migrations := testIssueMigrationsFS(t)
	at := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return at }
	if _, err := bootstrap.InitializeWorkspace(bootstrap.InitOptions{WorkspaceRoot: root, MigrationsFS: migrations, Clock: clock}); err != nil {
		t.Fatal(err)
	}
	created, err := Create(CreateOptions{WorkspaceRoot: root, MigrationsFS: migrations, Kind: "task",
		Title: "Original title", Actor: "human:mark", IdempotencyKey: "create-dates", Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	options := GetOptions{WorkspaceRoot: root, MigrationsFS: migrations, ID: created.ID}
	path := journalPathForWorkspace(t, root)
	at = at.Add(time.Hour)
	if _, err := Update(UpdateOptions{WorkspaceRoot: root, MigrationsFS: migrations, ID: created.ID,
		Actor: "human:mark", IdempotencyKey: "priority-dates", Priority: intPointer(2), now: clock}); err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, nil)
	// Keep the real scalar effects and retry receipt. Only the activity's
	// description of those effects is inconsistent with the Event.
	rewriteLastIssueActivity(t, path, "issue-updated", `{"changes":[{"field":"title","from":"Original title","to":"Invented title"}]}`)
	if _, err := journal.RebuildWorkspace(root, migrations); err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, nil)
	detail, err := ReadIssueDetail(options)
	if err != nil || detail.Title != "Original title" || detail.Priority == nil || *detail.Priority != 2 {
		t.Fatalf("priority update = %+v, err = %v", detail, err)
	}
	rewriteLastIssueActivity(t, path, "issue_updated", `{"field":"title","to":"Invented title"}`)
	if _, err := journal.RebuildWorkspace(root, migrations); err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, nil)

	at = at.Add(time.Hour + 246913578*time.Nanosecond)
	if _, err := Update(UpdateOptions{WorkspaceRoot: root, MigrationsFS: migrations, ID: created.ID,
		Actor: "human:mark", IdempotencyKey: "title-dates", Title: stringPointer("Real edit"), now: clock}); err != nil {
		t.Fatal(err)
	}
	want := at.Format(time.RFC3339Nano)
	assertEditedAt(t, options, want)
	at = at.Add(time.Hour)
	if _, err := Transition(TransitionOptions{WorkspaceRoot: root, MigrationsFS: migrations, ID: created.ID,
		Actor: "human:mark", IdempotencyKey: "cancel-dates", ToState: "cancelled", Reason: "Test dates", now: clock}); err != nil {
		t.Fatal(err)
	}
	rewriteLastIssueActivity(t, path, "ac_added", `null`)
	if _, err := journal.RebuildWorkspace(root, migrations); err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, want)

	// The previous edit projection recorded positive dates only. An already
	// applied priority or status Event must be classified again on first read.
	conn := openIssueDB(t, filepath.Join(config.LedgerDir(root), config.DatabaseFileName))
	_, err = conn.Exec(`DELETE FROM projection_issue_edits WHERE occurred_at IS NULL;
		DROP INDEX idx_issue_edit_activity;
		UPDATE projection_meta SET projection_schema_version=32`)
	closeIssueTestDB(t, conn)
	if err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, want)
}

func rewriteLastIssueActivity(t *testing.T, path, name, details string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfter(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n"))
	var event journal.Event
	if err := json.Unmarshal(lines[len(lines)-1], &event); err != nil {
		t.Fatal(err)
	}
	for _, effect := range event.Effects {
		if effect.Op == "activity" && effect.Table == "activity_log" {
			effect.Values["event"] = name
			effect.Values["details"] = details
			line, err := journal.MarshalCanonicalJSON(event)
			if err != nil {
				t.Fatal(err)
			}
			lines[len(lines)-1] = append(line, '\n')
			if err := os.WriteFile(path, bytes.Join(lines, nil), 0o600); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("last Event has no activity")
}

func TestIssueEditQueryUsesActivityIndex(t *testing.T) {
	t.Parallel()
	root := viewWork(t)
	conn := openIssueDB(t, filepath.Join(config.LedgerDir(root), config.DatabaseFileName))
	defer closeIssueTestDB(t, conn)
	rows, err := conn.Query("EXPLAIN QUERY PLAN "+issueEditQuery, "T1", "T1")
	if err != nil {
		t.Fatal(err)
	}
	defer closeIssueRows(rows)
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(plan, "\n"), "SEARCH a USING INDEX idx_issue_edit_activity (ref_id=?)") {
		t.Fatalf("historical edit lookup must search by issue ID: %v", plan)
	}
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
	if _, err := conn.Exec(`INSERT INTO activity_log(id, journal_event_id, ref_type, ref_id, event, occurred_at)
		VALUES ('ACT-7', 'EVT-legacy', 'issue', 'T1', 'ac_added', '2026-06-06T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, "2026-06-06T00:00:00Z")
}

func TestIssueDetailReplaysDatedHistoricalCriterion(t *testing.T) {
	t.Parallel()
	root, path, fixture := historicalIssueFixture(t)
	migrations := testIssueMigrationsFS(t)
	lines := bytes.SplitAfter(fixture, []byte("\n"))
	if err := os.WriteFile(path, bytes.Join(lines[:6], nil), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.RebuildWorkspace(root, migrations); err != nil {
		t.Fatal(err)
	}
	options := GetOptions{WorkspaceRoot: root, MigrationsFS: migrations, ID: "FID-p20-revision"}
	// The earlier revision-only updates say nothing about a text edit.
	assertEditedAt(t, options, nil)
	if err := os.WriteFile(path, fixture, 0o600); err != nil {
		t.Fatal(err)
	}
	// Catch-up and rebuild must both recover the criterion's Event time, even
	// though this Event predates the criterion activity row.
	assertEditedAt(t, options, "2026-08-11T00:06:00Z")
	if _, err := journal.RebuildWorkspace(root, migrations); err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, "2026-08-11T00:06:00Z")

	// A projection from before the edit index must be replaced on its first
	// read so an already-applied criterion acquires its historical date.
	conn := openIssueDB(t, filepath.Join(config.LedgerDir(root), config.DatabaseFileName))
	_, err := conn.Exec(`DROP TABLE projection_issue_edits;
		UPDATE schema_migrations SET version=50;
		UPDATE projection_meta SET projection_schema_version=31`)
	closeIssueTestDB(t, conn)
	if err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, "2026-08-11T00:06:00Z")
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, fixture) {
		t.Fatalf("the first read changed the historical journal: %v", err)
	}
}

func TestIssueDetailReplaysLegacyFieldAndActivityEdits(t *testing.T) {
	t.Parallel()
	root, path, fixture := historicalIssueFixture(t)
	const id = "FID-p20-revision"
	options := GetOptions{WorkspaceRoot: root, MigrationsFS: testIssueMigrationsFS(t), ID: id}
	journalBytes := bytes.SplitAfter(fixture, []byte("\n"))[0]
	update := func(title string) journal.Effect {
		return journal.Effect{Op: "update", Table: "issues", PK: map[string]any{"id": id}, Values: map[string]any{"title": title}}
	}
	activity := func(eventID, activityID, at string) journal.Effect {
		return journal.Effect{Op: "activity", Table: "activity_log", PK: map[string]any{"id": activityID},
			Values: map[string]any{"journal_event_id": eventID, "ref_type": "issue", "ref_id": id,
				"event": "ac_added", "occurred_at": at}}
	}
	singleFieldActivity := func(eventID, activityID, at, field string, value any) journal.Effect {
		effect := activity(eventID, activityID, at)
		effect.Values["event"] = "issue_updated"
		effect.Values["details"] = map[string]any{"field": field, "to": value}
		return effect
	}
	for _, step := range []struct {
		id, family, at string
		effect         journal.Effect
		want           any
	}{
		{"EVT-same-title", "issue.updated", "2026-08-11T00:01:00Z", update("Revision golden"), nil},
		{"EVT-legacy-title", "issue.updated", "2026-08-11T00:01:00.246913578Z", update("Renamed"), "2026-08-11T00:01:00.246913578Z"},
		{"EVT-same-title-again", "issue.updated", "2026-08-11T00:01:00.5Z", update("Renamed"), "2026-08-11T00:01:00.246913578Z"},
		{"EVT-legacy-activity", "issue.ac_added", "2026-08-11T00:01:00.876543219Z",
			activity("EVT-legacy-activity", "ACT-historical-criterion", "2026-08-11T00:01:00Z"), "2026-08-11T00:01:00.876543219Z"},
		// A generic imported activity row supplies its own date, which can
		// predate the Event that imported it.
		{"EVT-imported-activity", "activity.seeded", "2026-08-11T00:02:00Z",
			activity("EVT-imported-activity", "ACT-imported-criterion", "2026-08-11T00:01:00.8Z"), "2026-08-11T00:01:00.876543219Z"},
		{"EVT-single-field-title", "issue.updated", "2026-08-11T00:03:00.246913578Z",
			singleFieldActivity("EVT-single-field-title", "ACT-legacy-single-title", "2026-08-11T00:03:00Z", "title", "Changed"), "2026-08-11T00:03:00.246913578Z"},
		{"EVT-single-field-priority", "issue.updated", "2026-08-11T00:04:00Z",
			singleFieldActivity("EVT-single-field-priority", "ACT-legacy-single-priority", "2026-08-11T00:04:00Z", "priority", 2), "2026-08-11T00:03:00.246913578Z"},
	} {
		at, err := time.Parse(time.RFC3339Nano, step.at)
		if err != nil {
			t.Fatal(err)
		}
		event := journal.Event{EventID: step.id, EventSchema: journal.EventSchemaV1, EventType: step.family, OccurredAt: at,
			Actor: journal.Actor{Role: "developer"}, Command: journal.Command{Argv: []string{"fid", "issue"}, CWD: ".", FIDVersion: "0.1.0"},
			Effects: []journal.Effect{step.effect}}
		line, err := journal.MarshalCanonicalJSON(event)
		if err != nil {
			t.Fatal(err)
		}
		journalBytes = append(append(journalBytes, line...), '\n')
		if err := os.WriteFile(path, journalBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		assertEditedAt(t, options, step.want)
	}
	if _, err := journal.RebuildWorkspace(root, options.MigrationsFS); err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, "2026-08-11T00:03:00.246913578Z")

	// Version 33 did not classify the historical single-field title Event.
	// Its activity row alone lacks the Event's fractional seconds.
	conn := openIssueDB(t, filepath.Join(config.LedgerDir(root), config.DatabaseFileName))
	_, err := conn.Exec(`DELETE FROM projection_issue_edits WHERE event_id='EVT-single-field-title';
		UPDATE projection_meta SET projection_schema_version=33`)
	closeIssueTestDB(t, conn)
	if err != nil {
		t.Fatal(err)
	}
	assertEditedAt(t, options, "2026-08-11T00:03:00.246913578Z")
}

func historicalIssueFixture(t *testing.T) (root, path string, fixture []byte) {
	t.Helper()
	root = gittest.NewWorkspace(t)
	dir := filepath.Join(config.LedgerDir(root), "journal")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join("..", "..", "testdata", "journal", "p20-issue-revision-effects.golden.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return root, filepath.Join(dir, "2026-08-11.jsonl"), fixture
}
