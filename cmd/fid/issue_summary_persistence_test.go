package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/projectioncmp"
)

func TestFirstIssueReadUpgradesPreSummaryProjection(t *testing.T) {
	t.Parallel()
	root := clonePristineWorkspace(t)
	_, receipt := runFIDCommand(t, root, "issue", "create", "--kind", "task", "--title", "Before summaries", "--actor", "human:mark")
	id := parseCreatedIssueID(t, receipt)
	runFIDCommand(t, root, "issue", "ac", "add", id, "--text", "Preserve this criterion", "--ordinal", "1", "--actor", "human:mark")
	runFIDCommand(t, root, "issue", "update", id, "--title", "Still before summaries", "--actor", "human:mark")
	before := snapshotWorkspacePersistence(t, root)
	if bytes.Contains(before.journalBytes(), []byte(`"summary"`)) || bytes.Contains(before.journalBytes(), []byte(`\"summary\"`)) {
		t.Fatal("an absent summary changed the serialized Events")
	}

	// Start the read with the previous on-disk schema and checkpoint.
	path := config.WorkspacePathsForRoot(root).DatabasePath
	conn, err := fiddb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`ALTER TABLE issues DROP COLUMN summary;
		UPDATE schema_migrations SET version=49;
		UPDATE projection_meta SET projection_schema_version=30`); err != nil {
		closeCommandDB(t, conn)
		t.Fatal(err)
	}
	closeCommandDB(t, conn)

	assertIssueSummary(t, root, id, nil)
	after := snapshotWorkspacePersistence(t, root)
	if !before.equal(after) {
		t.Fatalf("first read changed journal bytes or pre-existing projection records: %v", projectioncmp.Compare(before.database, after.database))
	}
}

func TestIssueSummarySurvivesExportImport(t *testing.T) {
	t.Parallel()
	root := clonePristineWorkspace(t)
	id := createIssueWithSummary(t, root, "task", "Export summary", "Original explanation.")
	const summary = "Revised explanation for the archive."
	runFIDCommand(t, root, "issue", "update", id, "--summary", summary, "--actor", "human:mark")
	archive := filepath.Join(t.TempDir(), "export.zip")
	runFIDCommand(t, root, "--json", "export", "create", archive)
	target := gittest.NewWorkspace(t)
	runFIDCommand(t, target, "--json", "export", "import", archive, "--repository", target, "--idempotency-key", "summary-export")
	assertIssueSummary(t, target, id, summary)
}

func TestIssueSummarySurvivesBackupRestore(t *testing.T) { //nolint:paralleltest // The backup transport stub replaces PATH for Git lookup.
	stubBackupPushForJournalEdits(t)
	fixture := newBackupFixture(t)
	root, projectID := fixture.project()
	fixture.setTarget(fixture.target)
	fixture.env = append(fixture.env,
		"FID_TEST_PUSH_MARKER="+filepath.Join(fixture.base, "stubbed-push"),
		"FID_TEST_JOURNAL_LOCK="+filepath.Join(config.LedgerDir(root), "write.lock"))
	id := createIssueWithSummary(t, root, "task", "Backup summary", "Original explanation.")
	const summary = "Revised explanation for the person restoring the ledger."
	runFIDCommand(t, root, "issue", "update", id, "--summary", summary, "--actor", "human:mark")
	cleared := createIssueWithSummary(t, root, "task", "Cleared summary", "Remove this explanation before backup.")
	runFIDCommand(t, root, "issue", "update", cleared, "--clear-summary", "--actor", "human:mark")

	record, _ := decodeBackupSuccess(t, fixture.backup(root, "--json"))
	if record.Commit == nil || fixture.targetMain() != "" {
		t.Fatalf("expected a local backup commit and no push, got %+v", record)
	}
	if _, err := os.Stat(filepath.Join(fixture.base, "stubbed-push")); err != nil {
		t.Fatalf("backup did not reach the stubbed transport: %v", err)
	}
	// The backup wrote the real Git tree. Fetch it into the local restore
	// fixture so no push is needed to exercise restore.
	fixture.targetGit("fetch", "-q", fixture.clone(), *record.Commit+":refs/heads/main")
	target := fixture.restoreWorkspace(projectID)
	decodeRestoreSuccess(t, fixture.restore(target, "--json"))
	assertIssueSummary(t, target, id, summary)
	assertIssueSummary(t, target, cleared, nil)
	if !bytes.Equal(snapshotWorkspacePersistence(t, target).journalBytes(), snapshotWorkspacePersistence(t, root).journalBytes()) {
		t.Fatal("restored journal bytes differ from the backup source")
	}
}
