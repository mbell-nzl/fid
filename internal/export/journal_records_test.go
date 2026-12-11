package export

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/bootstrap"
	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
)

func TestJournalEditsExportImportRecords(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	if _, err := bootstrap.InitializeWorkspace(bootstrap.InitOptions{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t)}); err != nil {
		t.Fatal(err)
	}
	assertExportFileRecords(t, root)
	archive := filepath.Join(t.TempDir(), "ledger.zip")
	if _, err := Create(CreateOptions{WorkspaceRoot: root, ArchivePath: archive}); err != nil {
		t.Fatal(err)
	}
	entries := archiveEntries(t, archive)
	for _, name := range entries {
		if name == "fid.sqlite" {
			t.Fatal("archive must derive local records from journal bytes")
		}
	}
	imported := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	if _, err := Import(ImportOptions{ArchivePath: archive, RepositoryRoot: imported, MigrationsFS: testMigrationsFS(t), IdempotencyKey: "file-records"}); err != nil {
		t.Fatal(err)
	}
	before := assertExportFileRecords(t, imported)
	if _, err := journal.RebuildWorkspace(imported, testMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	after := assertExportFileRecords(t, imported)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("import/rebuild file records differ: %v/%v", before, after)
	}
	second := filepath.Join(t.TempDir(), "reexport.zip")
	if _, err := Create(CreateOptions{WorkspaceRoot: imported, ArchivePath: second}); err != nil {
		t.Fatal(err)
	}
	if archiveManifest(t, archive)["terminal_event_hash"] != archiveManifest(t, second)["terminal_event_hash"] {
		t.Fatal("local recording metadata changed exported history")
	}
}

func assertExportFileRecords(t *testing.T, root string) []fiddb.ProjectionFile {
	t.Helper()
	ledger := config.LedgerDir(root)
	conn, err := fiddb.Open(filepath.Join(ledger, "fid.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	records, err := fiddb.ReadProjectionFiles(conn)
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(ledger, "journal", "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != len(files) || len(records) == 0 {
		t.Fatalf("records/files = %d/%d", len(records), len(files))
	}
	for i, record := range records {
		path := filepath.Join(ledger, "journal", record.File)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if record.Size != info.Size() || record.MtimeNS != info.ModTime().UnixNano() || record.AppliedBytes != int64(len(raw)) || record.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) || record.RecordedAtNS <= 0 || record.RecordedAtNS > time.Now().UnixNano() {
			t.Fatalf("incorrect file record: %+v", record)
		}
		records[i].RecordedAtNS = 0
	}
	if err := journal.ValidateProjectionBuild(conn); err != nil {
		t.Fatal(err)
	}
	return records
}
