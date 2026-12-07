package journal

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestFreshReadsCatchUpAdmissionMatchesReplay(t *testing.T) {
	t.Parallel()
	for _, rule := range []string{"valid", "repeat", "dated", "aggregate", "shape", "decode"} {
		t.Run(rule, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, admissionPrefix(), "freshen")
			e := admissionLaneRaise()
			switch rule {
			case "repeat":
				e.EventID = admissionPrefix()[0].EventID
			case "dated":
				e.EventID = "EVT-20261110-000009"
			case "aggregate":
				e.Aggregate.Sequence = 4
			case "shape":
				e.EventType = "unknown.family"
			}
			raw, err := MarshalCanonicalJSON(e)
			if err != nil {
				t.Fatal(err)
			}
			if rule == "decode" {
				raw = []byte("{bad}")
			}
			// Include a valid pending Event before the bad one. Preflight must
			// refuse stateful/shape failures before applying that pending Event.
			prefix := admissionIssueCreated()
			prefix.EventID = "EVT-unrelated"
			prefix.Effects[1].Values["journal_event_id"] = prefix.EventID
			prefixRaw, err := MarshalCanonicalJSON(prefix)
			if err != nil {
				t.Fatal(err)
			}
			pending := append(append(prefixRaw, '\n'), raw...)
			pending = append(pending, '\n')
			// A linked worktree appends to the same canonical journal.
			linked := gittest.AddWorktree(t, w.root)
			path := filepath.Join(config.LedgerDir(linked), "journal", filepath.Base(w.file))
			if err := os.WriteFile(path, append(bytes.Clone(w.prefix), pending...), 0600); err != nil {
				t.Fatal(err)
			}
			before := stateProjection(t, w.root)
			_, got := EnsureProjectionFresh(w.root, testProjectMigrationsFS(t))
			replay := openReplayDB(t, filepath.Join(t.TempDir(), "replay.sqlite"))
			defer closeProjectDB(t, replay)
			_, want := ReplayJournal(replay, w.journal, nil)
			reasons := map[string]string{"repeat": "journal repeats Event ID", "dated": "is out of order", "aggregate": "aggregate issue/FID-a sequence 4, want 2", "shape": "unsupported", "decode": "invalid character"}
			if reason := reasons[rule]; reason != "" && (want == nil || !strings.Contains(want.Error(), reason)) {
				t.Fatalf("replay refusal = %v, want %q", want, reason)
			}

			if rule != "valid" && want == nil {
				t.Fatal("replay admitted the invalid probe")
			}
			if (got == nil) != (want == nil) || got != nil && got.Error() != want.Error() {
				t.Fatalf("catch-up/replay = %v / %v", got, want)
			}
			if got != nil {
				if !reflect.DeepEqual(before, stateProjection(t, w.root)) {
					t.Fatal("refusal advanced projection")
				}
				return
			}
			conn := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
			defer closeProjectDB(t, conn)
			incremental := admissionTables(t, conn)
			if !reflect.DeepEqual(incremental, admissionTables(t, replay)) {
				t.Fatal("incremental/replay admission state differs")
			}
			closeProjectDB(t, conn)
			if _, err := RebuildWorkspace(w.root, testProjectMigrationsFS(t)); err != nil {
				t.Fatal(err)
			}
			conn = openReplayDB(t, filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
			defer closeProjectDB(t, conn)
			if !reflect.DeepEqual(incremental, admissionTables(t, conn)) {
				t.Fatal("rebuild admission state differs")
			}
			result, err := EnsureProjectionFresh(w.root, testProjectMigrationsFS(t))
			if err != nil || result.Decision != fiddb.ProjectionFresh || result.ReplayStats.EventsReplayed != 0 {
				t.Fatalf("fresh = %+v/%v", result, err)
			}
		})
	}
}

func admissionTables(t *testing.T, conn *sql.DB) []string {
	t.Helper()
	var result []string
	for _, query := range []string{
		`SELECT event_id,event_hash,line_hash,line,file,occurred_date FROM projection_event_ids ORDER BY event_id`,
		`SELECT type,id,sequence FROM projection_aggregates ORDER BY type,id`,
		`SELECT date,sequence FROM projection_dates ORDER BY date`,
	} {
		rows, err := conn.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values, pointers := make([]any, len(columns)), make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			result = append(result, fmt.Sprint(values))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return result
}

func TestFreshReadsCheckpointFallback(t *testing.T) {
	t.Parallel()
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprint(missing), func(t *testing.T) {
			t.Parallel()
			root, path := journalEditsWorkspace(t, true)
			// Touch neither size nor trusted mtime: the checkpoint check itself
			// must notice a changed last line and rebuild.
			checkpoint := filepath.Join(filepath.Dir(path), "2026-06-06.jsonl")
			old := time.Now().Add(-time.Hour)
			if err := os.Chtimes(checkpoint, old, old); err != nil {
				t.Fatal(err)
			}
			if _, err := RebuildWorkspace(root, testProjectMigrationsFS(t)); err != nil {
				t.Fatal(err)
			}
			if missing {
				if err := os.Remove(checkpoint); err != nil {
					t.Fatal(err)
				}
			} else {
				raw, err := os.ReadFile(checkpoint)
				if err != nil {
					t.Fatal(err)
				}
				edited := bytes.ReplaceAll(raw, []byte("Catch up replay"), []byte("CATCH UP REPLAY"))
				if bytes.Equal(raw, edited) {
					t.Fatal("checkpoint probe made no edit")
				}
				raw = edited
				if err := os.WriteFile(checkpoint, raw, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(checkpoint, old, old); err != nil {
					t.Fatal(err)
				}
			}
			result, err := EnsureProjectionFresh(root, testProjectMigrationsFS(t))
			if err != nil || result.Decision != fiddb.ProjectionRebuild {
				t.Fatalf("fallback = %+v/%v", result, err)
			}
			count := 3
			if missing {
				count = 2
			}
			if result.ReplayStats.EventsReplayed != count {
				t.Fatalf("fallback replayed %d Events, want %d", result.ReplayStats.EventsReplayed, count)
			}
			conn := openReplayDB(t, filepath.Join(config.LedgerDir(root), "fid.sqlite"))
			defer closeProjectDB(t, conn)
			var title string
			readErr := conn.QueryRow(`SELECT title FROM issues WHERE id='FID-d4e5f6'`).Scan(&title)
			if missing && readErr != sql.ErrNoRows || !missing && (readErr != nil || title != "CATCH UP REPLAY") {
				t.Fatalf("rebuilt checkpoint effect = %q/%v", title, readErr)
			}

		})
	}
}

func TestFreshReadsAdmissionStateAtomic(t *testing.T) {
	t.Parallel()
	for _, table := range []string{"projection_event_ids", "projection_aggregates", "projection_dates", "projection_meta"} {
		t.Run(table, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, admissionPrefix(), "freshen")
			conn := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
			defer closeProjectDB(t, conn)
			before := currentProjectionSnapshot(t, conn)
			if _, err := conn.Exec(`CREATE TRIGGER refuse_admission BEFORE INSERT ON ` + table + ` BEGIN SELECT RAISE(FAIL,'state failed'); END`); err != nil {
				t.Fatal(err)
			}
			e := admissionLaneRaise()
			hash, err := HashEvent(e)
			if err != nil {
				t.Fatal(err)
			}
			if err := ProjectEvent(conn, ProjectionInput{Event: e, EventHash: hash}); err == nil || !strings.Contains(err.Error(), "state failed") {
				t.Fatalf("state write = %v", err)
			}
			if !reflect.DeepEqual(before, currentProjectionSnapshot(t, conn)) {
				t.Fatal("state/checkpoint/effects did not roll back together")
			}
		})
	}
}

func TestFreshReadsCatchUpSkipsAppliedBytes(t *testing.T) {
	t.Parallel()
	w := newAdmissionWorkspace(t, admissionPrefix(), "freshen")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(w.file, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := RebuildWorkspace(w.root, testProjectMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	raw := bytes.Clone(w.prefix)
	raw[0] = '!'
	// Stat detection still hashes the prefix when the append changes size.
	// To isolate catch-up's parser from that separate guard, invoke replay's
	// incremental API on the current checkpoint.
	if err := os.WriteFile(w.file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	line, err := MarshalCanonicalJSON(admissionLaneRaise())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.file, append(append(raw, line...), '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	conn := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
	defer closeProjectDB(t, conn)
	stats, err := ReplayJournal(conn, w.journal, &ReplayOptions{StartFile: filepath.Base(w.file), StartOffset: int64(len(w.prefix))})
	if err != nil || stats.EventsReplayed != 1 {
		t.Fatalf("incremental parsing = %+v/%v", stats, err)
	}
	full := openReplayDB(t, filepath.Join(t.TempDir(), "full.sqlite"))
	defer closeProjectDB(t, full)
	_, err = ReplayJournal(full, w.journal, nil)
	var corrupt *CorruptJournalError
	if !errors.As(err, &corrupt) || corrupt.Line != 1 {
		t.Fatalf("full validation = %v", err)
	}
}

func TestFreshReadsUnrecordedEarlierFileRebuilds(t *testing.T) {
	t.Parallel()
	w := newAdmissionWorkspace(t, admissionPrefix(), "freshen")
	writeReplayEvents(t, filepath.Join(w.journal, "2026-11-09.jsonl"), writerRoleEvent("EVT-20261109-000001"))
	changes, err := AppliedHistoryChanges(w.root)
	if err != nil || len(changes) != 0 {
		t.Fatalf("new file was reported as an edit to applied history: %v/%v", changes, err)
	}

	result, err := EnsureProjectionFresh(w.root, testProjectMigrationsFS(t))
	if err != nil || result.Decision != fiddb.ProjectionRebuild || result.ReplayStats.EventsReplayed != 4 {
		t.Fatalf("inserted history = %+v/%v", result, err)
	}
}
