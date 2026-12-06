package journal

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestJournalEditsChangedStableStat(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"size", "mtime"} {
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			root, path := journalEditsWorkspace(t, true)
			old := time.Now().Add(-time.Hour)
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
			if _, err := RebuildWorkspace(root, testProjectMigrationsFS(t)); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			replacement, stamp := "DEVELOPER", old.Add(time.Second)
			if field == "size" {
				replacement, stamp = "Changed developer", old
			}
			if err := os.WriteFile(path, bytes.ReplaceAll(raw, []byte("Developer"), []byte(replacement)), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			result, err := EnsureProjectionFresh(root, testProjectMigrationsFS(t))
			if err != nil || result.Decision != fiddb.ProjectionRebuild || !reflect.DeepEqual(result.ChangedFiles, []string{path}) {
				t.Fatalf("changed %s = %+v/%v", field, result, err)
			}
		})
	}
}

func TestJournalEditsRecordsMatchReplayAndCatchUp(t *testing.T) {
	t.Parallel()
	root, path := journalEditsWorkspace(t, true)
	ledger := config.LedgerDir(root)
	conn := openReplayDB(t, filepath.Join(ledger, "fid.sqlite"))
	before := assertJournalFileRecords(t, conn, ledger)
	closeProjectDB(t, conn)
	replay := openReplayDB(t, filepath.Join(t.TempDir(), "replay.sqlite"))
	defer closeProjectDB(t, replay)
	if _, err := ReplayJournal(replay, filepath.Dir(path), nil); err != nil {
		t.Fatal(err)
	}
	if got := assertJournalFileRecords(t, replay, ledger); !reflect.DeepEqual(before, got) {
		t.Fatalf("replay records differ: %v/%v", before, got)
	}
	// An unprojected append through another worktree is normal catch-up.
	linked := gittest.AddWorktree(t, root)
	writeReplayFixture(t, linked, "replay-catchup-event.json", "2026-06-07.jsonl")
	// Give this independent Issue Event a new identity.
	added := filepath.Join(ledger, "journal", "2026-06-07.jsonl")
	raw, err := os.ReadFile(added)
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.ReplaceAll(raw, []byte("EVT-20260605-000003"), []byte("EVT-20260607-000001"))
	raw = bytes.ReplaceAll(raw, []byte("FID-d4e5f6"), []byte("FID-e5f6a7"))
	if err := os.WriteFile(added, raw, 0600); err != nil {
		t.Fatal(err)
	}
	result, err := EnsureProjectionFresh(root, testProjectMigrationsFS(t))
	if err != nil || result.Decision != fiddb.ProjectionCatchUp || len(result.ChangedFiles) != 0 {
		t.Fatalf("linked append = %+v/%v", result, err)
	}
	conn = openReplayDB(t, filepath.Join(ledger, "fid.sqlite"))
	after := assertJournalFileRecords(t, conn, ledger)
	closeProjectDB(t, conn)
	if len(after) != len(before)+1 {
		t.Fatalf("catch-up records = %v", after)
	}
	if _, err := RebuildWorkspace(root, testProjectMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	conn = openReplayDB(t, filepath.Join(ledger, "fid.sqlite"))
	defer closeProjectDB(t, conn)
	if got := assertJournalFileRecords(t, conn, ledger); !reflect.DeepEqual(after, got) {
		t.Fatalf("catch-up/rebuild records differ: %v/%v", after, got)
	}
}

func assertJournalFileRecords(t *testing.T, conn *sql.DB, ledger string) []fiddb.ProjectionFile {
	t.Helper()
	records, err := fiddb.ReadProjectionFiles(conn)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) == 0 {
		t.Fatal("no applied file records")
	}
	meta, _, err := fiddb.ReadProjectionMeta(conn)
	if err != nil {
		t.Fatal(err)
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
		applied := int64(len(raw))
		if record.File == meta.JournalFile {
			applied = meta.JournalOffset
		}
		if record.Size != info.Size() || record.MtimeNS != info.ModTime().UnixNano() || record.AppliedBytes != applied || record.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(raw[:applied])) || record.RecordedAtNS <= 0 || record.RecordedAtNS > time.Now().UnixNano() {
			t.Fatalf("invalid record: %+v, stat=%v applied=%d", record, info, applied)
		}
		records[i].RecordedAtNS = 0
	}
	return records
}

func TestJournalEditsCompletedFileIncludesAllBytes(t *testing.T) {
	t.Parallel()
	for _, catchup := range []bool{false, true} {
		t.Run(fmt.Sprint(catchup), func(t *testing.T) {
			t.Parallel()
			root, path := journalEditsWorkspace(t, false)
			file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.WriteString("\n \n"); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			writeReplayFixture(t, root, "replay-catchup-event.json", "2026-06-06.jsonl")
			if catchup {
				_, err = EnsureProjectionFresh(root, testProjectMigrationsFS(t))
			} else {
				_, err = RebuildWorkspace(root, testProjectMigrationsFS(t))
			}
			if err != nil {
				t.Fatal(err)
			}
			conn := openReplayDB(t, filepath.Join(config.LedgerDir(root), "fid.sqlite"))
			defer closeProjectDB(t, conn)
			assertJournalFileRecords(t, conn, config.LedgerDir(root))
		})
	}
}

func TestJournalEditsRecordsAdvanceAtomically(t *testing.T) {
	t.Parallel()
	conn := openReplayDB(t, filepath.Join(t.TempDir(), "projection.sqlite"))
	defer closeProjectDB(t, conn)
	event := replayRoleEvent("EVT-20260607-000001", "atomic-record")
	hash, err := HashEvent(event)
	if err != nil {
		t.Fatal(err)
	}
	record := fiddb.ProjectionFile{File: "2026-06-07.jsonl", Size: 42, MtimeNS: 1, AppliedBytes: 42, Digest: "sha256:fixture", RecordedAtNS: 2}
	input := ProjectionInput{Event: event, EventHash: hash, File: record.File, Offset: 42, AppliedFile: &record}
	if _, err := conn.Exec(`CREATE TRIGGER refuse_file_record BEFORE INSERT ON projection_files BEGIN SELECT RAISE(FAIL,'record failed'); END`); err != nil {
		t.Fatal(err)
	}
	if err := ProjectEvent(conn, input); err == nil {
		t.Fatal("failed file record committed")
	}
	var labels, checkpoints, files int
	if err := conn.QueryRow(`SELECT (SELECT count(*) FROM labels),(SELECT count(*) FROM projection_meta),(SELECT count(*) FROM projection_files)`).Scan(&labels, &checkpoints, &files); err != nil {
		t.Fatal(err)
	}
	if labels != 0 || checkpoints != 0 || files != 0 {
		t.Fatalf("failed record changed state: labels=%d checkpoint=%d files=%d", labels, checkpoints, files)
	}
	if _, err := conn.Exec(`DROP TRIGGER refuse_file_record`); err != nil {
		t.Fatal(err)
	}
	if err := ProjectEvent(conn, input); err != nil {
		t.Fatal(err)
	}
	meta, exists, err := fiddb.ReadProjectionMeta(conn)
	got, readErr := fiddb.ReadProjectionFiles(conn)
	if err != nil || !exists || meta.JournalOffset != record.AppliedBytes || readErr != nil || len(got) != 1 || got[0] != record {
		t.Fatalf("successful checkpoint/record = %+v/%v/%v %v/%v", meta, exists, err, got, readErr)
	}
}
