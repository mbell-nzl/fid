package journal

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
)

func TestFreshReadsAppendAllocatesFromAdmissionState(t *testing.T) {
	t.Parallel()
	w := newAdmissionWorkspace(t, admissionPrefix(), "freshen")
	reference := newReplayTracker()
	for _, e := range admissionPrefix() {
		if err := reference.add(e); err != nil {
			t.Fatal(err)
		}
	}
	corrupted := bytes.Clone(w.prefix)
	corrupted[0] = '!'
	if err := os.WriteFile(w.file, corrupted, 0600); err != nil {
		t.Fatal(err)
	}
	conn := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
	defer closeProjectDB(t, conn)
	for i, at := range []time.Time{admissionAt, admissionAt, admissionAt.Add(24 * time.Hour)} {
		e := admissionLaneRaise()
		if i > 0 {
			e = admissionIssueCreated()
			id := fmt.Sprintf("FID-allocate%d", i)
			e.Aggregate.ID = id
			e.Effects[0].PK["id"] = id
			e.Effects[1].PK["id"] = "ACT-" + id
			e.Effects[1].Values["ref_id"] = id
		}
		e.OccurredAt = at.Add(time.Minute)
		e.EventID = ""
		sequence, err := NextAggregateSequence(w.journal, e.Aggregate)
		if err != nil {
			t.Fatalf("allocation parsed applied history: %v", err)
		}
		wantSequence := reference.sequences[e.Aggregate.Type+"/"+e.Aggregate.ID] + 1
		if sequence != wantSequence {
			t.Fatalf("aggregate sequence = %d, full scan wants %d", sequence, wantSequence)
		}
		e.Aggregate.Sequence = sequence
		date := at.UTC().Format("20060102")
		id, err := FormatEventID(at, reference.dated.highest[date]+1)
		if err != nil {
			t.Fatal(err)
		}
		e.Effects[len(e.Effects)-1].Values["journal_event_id"] = id
		err = WithLock(w.root, LockOwner{Command: "allocation probe"}, func(lock *WriteLock) error {
			appended, err := CommitEvent(lock, conn, e)
			if err != nil {
				return err
			}
			if appended.EventID != id {
				return fmt.Errorf("allocated ID %s, full scan wants %s", appended.EventID, id)
			}
			return reference.add(appended)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	incremental := admissionTables(t, conn)
	restored, err := os.ReadFile(w.file)
	if err != nil {
		t.Fatal(err)
	}
	restored[0] = w.prefix[0]
	if err := os.WriteFile(w.file, restored, 0600); err != nil {
		t.Fatal(err)
	}
	closeProjectDB(t, conn)
	if _, err := RebuildWorkspace(w.root, testProjectMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	rebuilt := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
	defer closeProjectDB(t, rebuilt)
	if !reflect.DeepEqual(incremental, admissionTables(t, rebuilt)) {
		t.Fatal("live append/rebuild admission tables differ")
	}

}

func TestFreshReadsWriterWait(t *testing.T) {
	t.Parallel()
	prefix := admissionPrefix()
	for i := 0; i < 4000; i++ {
		prefix = append(prefix, writerRoleEvent(fmt.Sprintf("EVT-wait%06d", i)))
	}
	w := newAdmissionWorkspace(t, prefix, "replay")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(w.file, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := RebuildWorkspace(w.root, testProjectMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	// Poison applied history: either writer scanning it would refuse. Their
	// independent connections and the shared lock still serialize the appends.
	raw := bytes.Clone(w.prefix)
	raw[0] = '!'
	if err := os.WriteFile(w.file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(w.file, old, old); err != nil {
		t.Fatal(err)
	}
	migrationsFS := testProjectMigrationsFS(t)
	acquired, start := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	go func() {
		first <- WithLock(w.root, LockOwner{Command: "first writer"}, func(lock *WriteLock) error {
			close(acquired)
			<-start
			if _, err := EnsureProjectionFreshWithLock(lock, migrationsFS); err != nil {
				return err
			}
			conn, err := fiddb.Open(filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
			if err != nil {
				return err
			}
			defer closeReplayDB(conn)
			_, err = CommitEvent(lock, conn, admissionLaneRaise())
			return err
		})
	}()
	<-acquired
	begun := time.Now()
	close(start)
	err := WithLock(w.root, LockOwner{Command: "second writer"}, func(lock *WriteLock) error {
		t.Logf("second writer waited %s", time.Since(begun))
		if _, err := EnsureProjectionFreshWithLock(lock, migrationsFS); err != nil {
			return err
		}
		conn, err := fiddb.Open(filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
		if err != nil {
			return err
		}
		defer closeReplayDB(conn)
		e := admissionIssueCreated()
		e.EventID = "EVT-20261110-000005"
		e.Effects[1].Values["journal_event_id"] = e.EventID
		_, err = CommitEvent(lock, conn, e)
		return err
	})
	if firstErr := <-first; firstErr != nil {
		t.Fatal(firstErr)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestFreshReadsWriterTrustsAppliedPiece(t *testing.T) {
	t.Parallel()
	w := newAdmissionWorkspace(t, admissionPrefix(), "freshen")
	// Imported history lives in numbered pieces. Keep a later dated
	// checkpoint, so the piece's last line is ordinary trusted history.
	piece := filepath.Join(w.journal, "00000001.jsonl")
	if err := os.Rename(w.file, piece); err != nil {
		t.Fatal(err)
	}
	writeReplayEvents(t, w.file, admissionLaneRaise())
	if _, err := RebuildWorkspace(w.root, testProjectMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	raw := bytes.Clone(w.prefix)
	last := bytes.LastIndexByte(bytes.TrimSuffix(raw, []byte("\n")), '\n') + 1
	raw[last] = '!'
	if err := os.WriteFile(piece, raw, 0600); err != nil {
		t.Fatal(err)
	}
	err := WithLock(w.root, LockOwner{Command: "piece allocation"}, func(lock *WriteLock) error {
		e := admissionIssueCreated()
		e.EventID = "EVT-20261110-000005"
		e.Effects[1].Values["journal_event_id"] = e.EventID
		_, err := PrepareEvent(lock, e)
		return err
	})
	if err != nil {
		t.Fatalf("write parsed an applied piece: %v", err)
	}
}
