package journal

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/projectioncmp"
)

func TestJournalEditsCompletedFileGrowthRebuilds(t *testing.T) {
	t.Parallel()
	for _, insertEvent := range []bool{false, true} {
		name := "blank bytes"
		if insertEvent {
			name = "valid earlier Issue"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, earlier := journalEditsWorkspace(t, true)
			ledger := config.LedgerDir(root)
			checkpoint := filepath.Join(ledger, "journal", "2026-06-06.jsonl")
			later, err := os.ReadFile(checkpoint)
			if err != nil {
				t.Fatal(err)
			}
			// Leave room for another correctly sequenced Event in the first day.
			later = bytes.ReplaceAll(later, []byte("EVT-20260605-000003"), []byte("EVT-20260606-000001"))
			if err := os.WriteFile(checkpoint, later, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := RebuildWorkspace(root, testProjectMigrationsFS(t)); err != nil {
				t.Fatal(err)
			}
			original, err := os.ReadFile(earlier)
			if err != nil {
				t.Fatal(err)
			}
			added := []byte("\n \n")
			if insertEvent {
				added, err = os.ReadFile(replayFixturePath(t, "replay-catchup-event.json"))
				if err != nil {
					t.Fatal(err)
				}
				added = bytes.ReplaceAll(added, []byte("FID-d4e5f6"), []byte("FID-e5f6a7"))
			}
			edited := append(original, added...)
			if err := os.WriteFile(earlier, edited, 0600); err != nil {
				t.Fatal(err)
			}
			warnings, err := AppliedHistoryChanges(root)
			if err != nil {
				t.Fatal(err)
			}
			result, err := EnsureProjectionFresh(root, testProjectMigrationsFS(t))
			if err != nil || result.Decision != fiddb.ProjectionRebuild || !reflect.DeepEqual(result.ChangedFiles, []string{earlier}) {
				t.Fatalf("completed file growth = %+v/%v, want rebuild naming %s", result, err, earlier)
			}
			if !reflect.DeepEqual(warnings, []string{earlier}) {
				t.Fatalf("warning files = %v, want %s", warnings, earlier)
			}
			conn := openReplayDB(t, filepath.Join(ledger, "fid.sqlite"))
			assertJournalFileRecords(t, conn, ledger)
			var count int
			if err := conn.QueryRow(`SELECT count(*) FROM issues WHERE id='FID-e5f6a7'`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if insertEvent && count != 1 || !insertEvent && count != 0 {
				t.Fatalf("inserted Issue count = %d, insertEvent=%t", count, insertEvent)
			}
			fresh := snapshotLiveRecords(t, conn)
			closeProjectDB(t, conn)
			if _, err := RebuildWorkspace(root, testProjectMigrationsFS(t)); err != nil {
				t.Fatal(err)
			}
			conn = openReplayDB(t, filepath.Join(ledger, "fid.sqlite"))
			defer closeProjectDB(t, conn)
			if err := projectioncmp.Compare(fresh, snapshotLiveRecords(t, conn)); err != nil {
				t.Fatalf("freshness/rebuild parity: %v", err)
			}
			for path, want := range map[string][]byte{earlier: edited, checkpoint: later} {
				got, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("rebuild changed journal bytes in %s: %v", path, err)
				}
			}
		})
	}
}
