package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/issues"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestIssueDatesReadHistoricalSingleFieldActivity(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	clonePristineWorkspaceInto(t, root)
	id := createActivityCommandIssue(t, root, "Historical title")
	var want any
	for i, details := range []map[string]any{
		{"field": "priority", "to": 2},
		{"field": "title", "to": "Evidence review"},
		{"field": "priority", "to": 1},
	} {
		entry := newActivityCommandSeedIdentity(t, root, 100+i, 24*time.Hour)
		seedActivityCommandEntry(t, root, activityCommandSeed{
			eventID: entry.eventID, activityID: entry.activityID, refID: id,
			eventName: "issue_updated", actor: "developer", occurredAt: entry.occurredAt, details: details,
		})
		if i == 1 {
			want = entry.occurredAt
		}
		assertDate := func() {
			t.Helper()
			for _, read := range []struct {
				args []string
				op   string
			}{
				{[]string{"--json", "show", id}, "issue.show"},
				{[]string{"--json", "issue", "get", id}, "issue.get"},
			} {
				stdout, stderr := runFIDCommand(t, root, read.args...)
				if stderr != "" {
					t.Fatalf("%s stderr = %q", read.op, stderr)
				}
				issue := requireObject(t, decodeReadEnvelope(t, stdout, read.op).Result, "issue")
				if got, ok := issue["edited_at"]; !ok || got != want {
					t.Errorf("%s after %v: edited_at = %v (present %t), want %v", read.op, details, got, ok, want)
				}
			}
		}
		assertDate()
		runFIDCommand(t, root, "rebuild")
		assertDate()
	}
}

//nolint:paralleltest // The backup transport stub changes PATH for Git lookup.
func TestIssueDatesSurviveRebuildAndRestore(t *testing.T) {
	stubBackupPushForJournalEdits(t)
	fixture := newBackupFixture(t)
	root, projectID := fixture.project()
	fixture.setTarget(fixture.target)
	fixture.env = append(fixture.env,
		"FID_TEST_PUSH_MARKER="+filepath.Join(fixture.base, "stubbed-push"),
		"FID_TEST_JOURNAL_LOCK="+filepath.Join(config.LedgerDir(root), "write.lock"))
	createdAt := time.Date(2026, 6, 1, 18, 0, 0, 0, time.UTC)
	backdateGenesis(t, root, createdAt)
	created, err := issues.Create(issues.CreateOptions{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS,
		Kind: "task", Title: "Historical creation", Actor: "human:mark", IdempotencyKey: "dates-create",
		Clock: func() time.Time { return createdAt }})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := issues.Create(issues.CreateOptions{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS,
		Kind: "task", Title: "Historical title", Actor: "human:mark", IdempotencyKey: "dates-update-create",
		Clock: func() time.Time { return createdAt }})
	if err != nil {
		t.Fatal(err)
	}
	_, updateEvent := lifecycleResult(t, executeCommandForTest(root, "--json", "issue", "update", updated.ID,
		"--title", "Edited title", "--actor", "human:mark"), "issue.update")

	// This is a real criterion addition, later than the historical creation.
	_, event := lifecycleResult(t, executeCommandForTest(root, "--json", "issue", "ac", "add", created.ID,
		"--ordinal", "1", "--text", "Keep dates after restore", "--actor", "human:mark"), "issue.ac.add")
	assertDates := func(root string) {
		t.Helper()
		assertIssueDates(t, root, updated.ID, createdAt, updateEvent)
		assertIssueDates(t, root, created.ID, createdAt, event)
	}

	assertDates(root)
	runFIDCommand(t, root, "rebuild")
	assertDates(root)

	record, _ := decodeBackupSuccess(t, fixture.backup(root, "--json"))
	if record.Commit == nil || fixture.targetMain() != "" {
		t.Fatalf("expected a local backup commit and no push, got %+v", record)
	}
	// Fetch the local commit into the private restore fixture without pushing.
	fixture.targetGit("fetch", "-q", fixture.clone(), *record.Commit+":refs/heads/main")
	target := fixture.restoreWorkspace(projectID)
	decodeRestoreSuccess(t, fixture.restore(target, "--json"))
	assertDates(target)
}

func assertIssueDates(t *testing.T, root, id string, createdAt time.Time, event any) {
	t.Helper()
	wantEdited := requireObject(t, map[string]any{"event": event}, "event")["occurred_at"].(string)
	editedAt, err := time.Parse(time.RFC3339Nano, wantEdited)
	if err != nil {
		t.Fatal(err)
	}
	local := time.FixedZone("NZDT", 13*60*60)
	wantRow := "  Dates       created 2026-06-02 · edited " + editedAt.In(local).Format(time.DateOnly) + "\n"
	view := journalStatusFixtureAt(t, root)
	view.clock = func() time.Time { return editedAt.In(local) }
	shown := view.run("--json", "show", id)
	got := view.run("--json", "issue", "get", id)
	if shown.err != nil || got.err != nil {
		t.Fatalf("show=%v, get=%v", shown, got)
	}
	showIssue := requireObject(t, decodeReadEnvelope(t, shown.stdout, "issue.show").Result, "issue")
	getIssue := requireObject(t, decodeReadEnvelope(t, got.stdout, "issue.get").Result, "issue")
	if !reflect.DeepEqual(showIssue, getIssue) || getIssue["created_at"] != createdAt.Format(time.RFC3339) || getIssue["edited_at"] != wantEdited {
		t.Fatalf("show issue=%v, get issue=%v, want dates %s and %s", showIssue, getIssue, createdAt, wantEdited)
	}
	if text := view.run("show", id); text.err != nil || !strings.Contains(text.stdout, wantRow) {
		t.Fatalf("show missing %q: %v", wantRow, text)
	}
}
