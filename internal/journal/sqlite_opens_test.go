package journal

import (
	"database/sql/driver"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"modernc.org/sqlite"
)

var observedSQLiteOpens sync.Map

type sqliteOpens struct {
	mu          sync.Mutex
	connections []driver.Validator
}

// Supply the freshness observation used by the split read/refresh race test.
func readProjectionFreshness(ledgerDir string) (fiddb.ProjectionFreshness, fiddb.ProjectionMeta, error) {
	state, err := inspectProjectionFreshness(ledgerDir, currentValidationBuild(), nil, fiddb.Open)
	return state.decision, state.meta, err
}

func nextSequence(journalPath string) (int, error) {
	journalDir := filepath.Dir(journalPath)
	conn, err := openSequenceProjection(journalDir)
	if err != nil {
		return 0, err
	}
	defer closeReplayDB(conn)
	date := strings.ReplaceAll(strings.TrimSuffix(filepath.Base(journalPath), ".jsonl"), "-", "")
	return nextDatedSequence(conn, journalDir, date)
}

func init() {
	sqlite.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, dsn string) error {
		path, _, _ := strings.Cut(dsn, "?")
		if observed, ok := observedSQLiteOpens.Load(path); ok {
			validator, ok := conn.(driver.Validator)
			if !ok {
				return fmt.Errorf("SQLite connection does not expose validation state")
			}
			opens := observed.(*sqliteOpens)
			opens.mu.Lock()
			opens.connections = append(opens.connections, validator)
			opens.mu.Unlock()
		}
		return nil
	})
}

func countSQLiteOpens(t *testing.T, ledger string) *sqliteOpens {
	t.Helper()
	path := (&url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(ledger, "fid.sqlite"))}).String()
	opens := &sqliteOpens{}
	observedSQLiteOpens.Store(path, opens)
	t.Cleanup(func() { observedSQLiteOpens.Delete(path) })
	return opens
}

func (opens *sqliteOpens) assertClosed(t *testing.T, want int) {
	t.Helper()
	opens.mu.Lock()
	defer opens.mu.Unlock()
	if got := len(opens.connections); got != want {
		t.Errorf("SQLite opens = %d, want %d", got, want)
	}
	for i, conn := range opens.connections {
		if conn.IsValid() {
			t.Errorf("SQLite connection %d is still open after operation returned", i+1)
		}
	}
}

func TestProjectionSQLiteOpens(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		catchUp  bool
		broken   bool
		decision fiddb.ProjectionFreshness
		opens    int
		replayed int
	}{
		{name: "fresh", decision: fiddb.ProjectionFresh, opens: 1},
		{name: "catch-up without build validation", catchUp: true, decision: fiddb.ProjectionCatchUp, opens: 3, replayed: 1},
		{name: "failed validation-build read", broken: true, opens: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, admissionPrefix(), "replay")
			migrations := testProjectMigrationsFS(t)
			old := time.Now().Add(-time.Hour)
			if err := os.Chtimes(w.file, old, old); err != nil {
				t.Fatal(err)
			}
			if _, err := RebuildWorkspace(w.root, migrations); err != nil {
				t.Fatal(err)
			}
			ledger := config.LedgerDir(w.root)
			if tc.broken {
				conn := openReplayDB(t, filepath.Join(ledger, "fid.sqlite"))
				_, err := conn.Exec("DROP TABLE projection_validation")
				closeProjectDB(t, conn)
				if err != nil {
					t.Fatal(err)
				}
			}
			err := WithLock(w.root, LockOwner{Command: "projection refresh"}, func(lock *WriteLock) error {
				if tc.catchUp {
					if _, err := AppendEvent(lock, admissionLaneRaise()); err != nil {
						return err
					}
				}
				opens := countSQLiteOpens(t, ledger)
				result, err := EnsureProjectionFreshWithLock(lock, migrations)
				opens.assertClosed(t, tc.opens)
				if tc.broken {
					if err == nil || !strings.Contains(err.Error(), "read journal validation build") {
						t.Errorf("refresh = %+v, %v, want validation-build read error", result, err)
					}
					return nil
				}
				if err != nil {
					return err
				}
				if result.Decision != tc.decision || result.ReplayStats.EventsReplayed != tc.replayed {
					t.Errorf("refresh = %+v, want %s with %d events replayed", result, tc.decision, tc.replayed)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPrepareEventSharesSequenceConnection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		sequence int
		wantErr  string
	}{
		{name: "accepted", sequence: 2},
		{name: "aggregate sequence refused", sequence: 3, wantErr: "aggregate issue/FID-a sequence 3, want 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			testPrepareEventSharesSequenceConnection(t, tc.sequence, tc.wantErr)
		})
	}
}

func testPrepareEventSharesSequenceConnection(t *testing.T, sequence int, wantErr string) {
	t.Helper()
	w := newAdmissionWorkspace(t, admissionPrefix(), "freshen")
	event := admissionLaneRaise()
	event.Aggregate.Sequence = sequence
	// A supplied ID dated differently from the Event's UTC day needs both
	// date lookups as well as the aggregate sequence lookup.
	event.OccurredAt = event.OccurredAt.Add(24 * time.Hour)
	opens := countSQLiteOpens(t, config.LedgerDir(w.root))
	err := WithLock(w.root, LockOwner{Command: "prepare Event"}, func(lock *WriteLock) error {
		prepared, err := PrepareEvent(lock, event)
		if wantErr != "" {
			if err == nil || err.Error() != wantErr {
				t.Errorf("prepare error = %v, want %q", err, wantErr)
			}
			return nil
		}
		if err != nil {
			return err
		}
		if prepared.EventID != "EVT-20261110-000004" || prepared.Aggregate.Sequence != 2 {
			t.Errorf("prepared ID and aggregate sequence = %s, %d", prepared.EventID, prepared.Aggregate.Sequence)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	opens.assertClosed(t, 1)
}

func TestNextAggregateSequenceClosesConnection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		want    int
		wantErr string
	}{
		{name: "success", want: 2},
		{name: "aggregate lookup fails", wantErr: "read admission aggregate:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, admissionPrefix(), "freshen")
			ledger := config.LedgerDir(w.root)
			if tc.wantErr != "" {
				conn := openReplayDB(t, filepath.Join(ledger, "fid.sqlite"))
				_, err := conn.Exec("DROP TABLE projection_aggregates")
				closeProjectDB(t, conn)
				if err != nil {
					t.Fatal(err)
				}
			}
			opens := countSQLiteOpens(t, ledger)
			if err := WithLock(w.root, LockOwner{Command: "read aggregate sequence"}, func(_ *WriteLock) error {
				got, err := NextAggregateSequence(w.journal, Aggregate{Type: "issue", ID: "FID-a"})
				if tc.wantErr == "" {
					if got != tc.want || err != nil {
						t.Errorf("next aggregate sequence = %d, %v, want %d without error", got, err, tc.want)
					}
				} else if got != 0 || err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("next aggregate sequence = %d, %v, want 0 with error containing %q", got, err, tc.wantErr)
				}
				opens.assertClosed(t, 1)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
