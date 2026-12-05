package journal

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
)

func TestJournalEditsRebuildAppliedHistory(t *testing.T) {
	t.Parallel()
	for _, earlier := range []bool{false, true} {
		name := "checkpoint file"
		if earlier {
			name = "earlier day"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, path := journalEditsWorkspace(t, earlier)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			edited := bytes.ReplaceAll(raw, []byte("Developer"), []byte("DEVELOPER"))
			if bytes.Equal(raw, edited) {
				t.Fatal("fixture has no editable description")
			}
			if err := os.WriteFile(path, edited, 0600); err != nil {
				t.Fatal(err)
			}
			result, err := EnsureProjectionFresh(root, testProjectMigrationsFS(t))
			if err != nil || result.Decision != fiddb.ProjectionRebuild {
				t.Fatalf("refresh = %+v/%v, want rebuild", result, err)
			}
			conn := openReplayDB(t, filepath.Join(config.LedgerDir(root), "fid.sqlite"))
			defer closeProjectDB(t, conn)
			var value string
			if err := conn.QueryRow(`SELECT description FROM labels WHERE name='developer'`).Scan(&value); err != nil {
				t.Fatal(err)
			}
			if value != "DEVELOPER" {
				t.Fatalf("description = %q", value)
			}
		})
	}
}

func TestJournalEditsRefuseMalformedHistory(t *testing.T) {
	t.Parallel()
	root, path := journalEditsWorkspace(t, true)
	if err := os.WriteFile(path, []byte("{broken}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureProjectionFresh(root, testProjectMigrationsFS(t)); err == nil || !strings.Contains(err.Error(), "malformed journal") {
		t.Fatalf("refresh = %v, want corruption refusal", err)
	}
	conn := openReplayDB(t, filepath.Join(config.LedgerDir(root), "fid.sqlite"))
	defer closeProjectDB(t, conn)
	var value string
	if err := conn.QueryRow(`SELECT description FROM labels WHERE name='developer'`).Scan(&value); err != nil || value != "Developer" {
		t.Fatalf("refusal changed description: %q/%v", value, err)
	}
}

func TestJournalEditsTouchAndAppend(t *testing.T) {
	t.Parallel()
	root, path := journalEditsWorkspace(t, false)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	result, err := EnsureProjectionFresh(root, testProjectMigrationsFS(t))
	if err != nil || result.Decision != fiddb.ProjectionFresh {
		t.Fatalf("touch refresh = %+v/%v", result, err)
	}
	conn := openReplayDB(t, filepath.Join(config.LedgerDir(root), "fid.sqlite"))
	var modified int64
	if err := conn.QueryRow(`SELECT mtime_ns FROM projection_files WHERE file=?`, filepath.Base(path)).Scan(&modified); err != nil {
		t.Fatal(err)
	}
	closeProjectDB(t, conn)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if modified != info.ModTime().UnixNano() {
		t.Fatalf("touch stat not refreshed: %d", modified)
	}
	appendReplayFixtureLine(t, root, "replay-catchup-event.json", filepath.Base(path))
	result, err = EnsureProjectionFresh(root, testProjectMigrationsFS(t))
	if err != nil || result.Decision != fiddb.ProjectionCatchUp || result.ReplayStats.EventsReplayed != 1 {
		t.Fatalf("append refresh = %+v/%v", result, err)
	}
}

func TestJournalEditsMissingAndTruncated(t *testing.T) {
	t.Parallel()
	for _, remove := range []bool{true, false} {
		name := "truncated"
		if remove {
			name = "missing"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, path := journalEditsWorkspace(t, false)
			// Keep the checkpoint in another file. Losing the first file must be
			// detected even when the terminal event still matches.
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			lines := bytes.SplitAfter(raw, []byte("\n"))
			if err := os.WriteFile(path, lines[0], 0600); err != nil {
				t.Fatal(err)
			}
			second := filepath.Join(filepath.Dir(path), "2026-06-06.jsonl")
			if err := os.WriteFile(second, bytes.ReplaceAll(lines[1], []byte("EVT-20260605-000002"), []byte("EVT-20260606-000001")), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := RebuildWorkspace(root, testProjectMigrationsFS(t)); err != nil {
				t.Fatal(err)
			}
			if remove {
				err = os.Remove(path)
			} else {
				err = os.Truncate(path, 0)
			}
			if err != nil {
				t.Fatal(err)
			}
			result, err := EnsureProjectionFresh(root, testProjectMigrationsFS(t))
			if err != nil || result.Decision != fiddb.ProjectionRebuild {
				t.Fatalf("refresh = %+v/%v, want rebuild", result, err)
			}
		})
	}
}

func TestJournalEditsRacyTimestamp(t *testing.T) {
	t.Parallel()
	root, path := journalEditsWorkspace(t, true)
	conn := openReplayDB(t, filepath.Join(config.LedgerDir(root), "fid.sqlite"))
	var recorded int64
	if err := conn.QueryRow(`SELECT recorded_at_ns FROM projection_files WHERE file=?`, filepath.Base(path)).Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	// Simulate a coarse filesystem: both the recorded stat and an edit within
	// its timestamp tick have the same mtime, slightly before the record.
	stamp := time.Unix(0, recorded).Add(-time.Millisecond)
	if _, err := conn.Exec(`UPDATE projection_files SET mtime_ns=? WHERE file=?`, stamp.UnixNano(), filepath.Base(path)); err != nil {
		t.Fatal(err)
	}
	closeProjectDB(t, conn)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.ReplaceAll(raw, []byte("Developer"), []byte("DEVELOPER")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	result, err := EnsureProjectionFresh(root, testProjectMigrationsFS(t))
	if err != nil || result.Decision != fiddb.ProjectionRebuild {
		t.Fatalf("racy refresh = %+v/%v, want rebuild", result, err)
	}
}

func journalEditsWorkspace(t *testing.T, earlier bool) (string, string) {
	t.Helper()
	root := newReplayWorkspace(t)
	writeReplayFixture(t, root, "replay-v1.golden.jsonl", "2026-06-05.jsonl")
	path := filepath.Join(config.LedgerDir(root), "journal", "2026-06-05.jsonl")
	if earlier {
		writeReplayFixture(t, root, "replay-catchup-event.json", "2026-06-06.jsonl")
	}
	if _, err := RebuildWorkspace(root, testProjectMigrationsFS(t)); err != nil {
		t.Fatal(err)
	}
	return root, path
}
