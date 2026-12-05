package journal

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/projectioncmp"
)

func TestJournalEditsLiveAppendRecords(t *testing.T) {
	t.Parallel()
	for _, idempotent := range []bool{false, true} {
		t.Run(fmt.Sprintf("idempotent=%t", idempotent), func(t *testing.T) {
			t.Parallel()
			root, conn := newIdempotencyWorkspace(t)
			ledger := config.LedgerDir(root)
			if _, err := ReplayJournal(conn, filepath.Join(ledger, "journal"), nil); err != nil {
				t.Fatal(err)
			}
			for i, day := range []int{5, 5, 8} {
				if i == 2 {
					addLiveRolloverBytes(t, ledger)
				}
				if err := commitLiveRecordEvent(root, conn, idempotent, day, fmt.Sprintf("label-%d", i)); err != nil {
					t.Fatal(err)
				}
				want := 1
				if i == 2 {
					want = 4 // Prior checkpoint, two blank files, and the new checkpoint.
				}
				if got := len(assertJournalFileRecords(t, conn, ledger)); got != want {
					t.Fatalf("append %d: records = %d, want %d", i, got, want)
				}
			}
			before := snapshotLiveRecords(t, conn)
			closeProjectDB(t, conn)
			if _, err := RebuildWorkspace(root, testProjectMigrationsFS(t)); err != nil {
				t.Fatal(err)
			}
			conn = openReplayDB(t, filepath.Join(ledger, "fid.sqlite"))
			defer closeProjectDB(t, conn)
			assertJournalFileRecords(t, conn, ledger)
			if err := projectioncmp.Compare(before, snapshotLiveRecords(t, conn)); err != nil {
				t.Fatalf("live append/rebuild parity: %v", err)
			}
		})
	}
}

func TestJournalEditsLiveRolloverRecordsAtomic(t *testing.T) {
	t.Parallel()
	for _, idempotent := range []bool{false, true} {
		t.Run(fmt.Sprintf("idempotent=%t", idempotent), func(t *testing.T) {
			t.Parallel()
			root, conn := newIdempotencyWorkspace(t)
			defer closeProjectDB(t, conn)
			ledger := config.LedgerDir(root)
			if _, err := ReplayJournal(conn, filepath.Join(ledger, "journal"), nil); err != nil {
				t.Fatal(err)
			}
			if err := commitLiveRecordEvent(root, conn, idempotent, 5, "first"); err != nil {
				t.Fatal(err)
			}
			addLiveRolloverBytes(t, ledger)
			before := snapshotLiveRecords(t, conn)
			if _, err := conn.Exec(`CREATE TRIGGER refuse_completed_record BEFORE INSERT ON projection_files WHEN NEW.file='2026-06-06.jsonl' BEGIN SELECT RAISE(FAIL,'completed record failed'); END`); err != nil {
				t.Fatal(err)
			}
			if err := commitLiveRecordEvent(root, conn, idempotent, 8, "second"); err == nil || !strings.Contains(err.Error(), "completed record failed") {
				t.Fatalf("rollover = %v, want completed record failure", err)
			}
			if err := projectioncmp.Compare(before, snapshotLiveRecords(t, conn)); err != nil {
				t.Fatalf("failed rollover changed projection: %v", err)
			}
		})
	}
}

func commitLiveRecordEvent(root string, conn *sql.DB, idempotent bool, day int, name string) error {
	event := testIdempotentLabelEvent()
	event.Aggregate.ID = name
	event.Effects[0].PK["name"] = name
	event.OccurredAt = time.Date(2026, 6, day, 12, 0, 0, 0, time.UTC)
	request := testIdempotencyRequest()
	request.IdempotencyKey = name
	return WithLock(root, LockOwner{Command: "test live records"}, func(lock *WriteLock) error {
		if !idempotent {
			event.Idempotency = &EventIdempotency{request.IdempotencyKey, request.RequestDigest, request.OperationScope}
			prepared, err := PrepareEvent(lock, event)
			if err != nil {
				return err
			}
			prepared.Effects = append(prepared.Effects, idempotencyResultEffect(request, prepared, name, `{"replayed":false}`))
			_, err = CommitEvent(lock, conn, prepared)
			return err
		}
		_, err := CommitIdempotent(lock, conn, request, event, func(Event) (IdempotencyMutation, error) {
			return IdempotencyMutation{EntityID: name, ResultJSON: `{"replayed":false}`}, nil
		})
		return err
	})
}

func addLiveRolloverBytes(t *testing.T, ledger string) {
	t.Helper()
	path := filepath.Join(ledger, "journal", "2026-06-05.jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, []byte("\n \n")...), 0600); err != nil {
		t.Fatal(err)
	}
	for _, day := range []int{6, 7} {
		if err := os.WriteFile(filepath.Join(ledger, "journal", fmt.Sprintf("2026-06-%02d.jsonl", day)), []byte(" \n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func snapshotLiveRecords(t *testing.T, conn *sql.DB) projectioncmp.Snapshot {
	t.Helper()
	if err := projectioncmp.ValidateLocal(conn, time.Unix(0, 1), projectioncmp.CurrentBuild(), true); err != nil {
		t.Fatal(err)
	}
	snapshot, err := projectioncmp.Read(conn)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
