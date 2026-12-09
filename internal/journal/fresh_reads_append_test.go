package journal

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
)

func TestFreshReadsLiveAppendWhitespaceTailMatchesReplay(t *testing.T) {
	t.Parallel()
	for _, idempotent := range []bool{false, true} {
		for _, tc := range []struct {
			name string
			day  int
			tail string
		}{
			{"terminated whitespace", 5, "\n \t\n"},
			{"unterminated whitespace", 5, "\n \t"},
			{"unterminated across read blocks", 5, "\n" + strings.Repeat(" \t", 4096) + "\r"},
			{"rollover into whitespace file", 6, " \t"},
		} {
			t.Run(fmt.Sprintf("idempotent=%t/%s", idempotent, tc.name), func(t *testing.T) {
				t.Parallel()
				root, conn := newIdempotencyWorkspace(t)
				defer closeProjectDB(t, conn)
				journalDir := filepath.Join(config.LedgerDir(root), "journal")
				if _, err := ReplayJournal(conn, journalDir, nil); err != nil {
					t.Fatal(err)
				}
				if err := commitLiveRecordEvent(root, conn, idempotent, 5, "first"); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(journalDir, fmt.Sprintf("2026-06-%02d.jsonl", tc.day))
				var prefix []byte
				if tc.day == 5 {
					var err error
					prefix, err = os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(path, append(prefix, tc.tail...), 0600); err != nil {
					t.Fatal(err)
				}
				result, err := EnsureProjectionFresh(root, testProjectMigrationsFS(t))
				if err != nil || result.Decision != fiddb.ProjectionFresh || result.ReplayStats.EventsReplayed != 0 {
					t.Fatalf("whitespace tail freshness = %+v/%v", result, err)
				}
				if err := commitLiveRecordEvent(root, conn, idempotent, tc.day, "second"); err != nil {
					t.Fatal(err)
				}
				full := openReplayDB(t, filepath.Join(t.TempDir(), "full.sqlite"))
				defer closeProjectDB(t, full)
				if _, err := ReplayJournal(full, journalDir, nil); err != nil {
					t.Fatal(err)
				}
				live, replayed := admissionTables(t, conn), admissionTables(t, full)
				if !reflect.DeepEqual(live, replayed) {
					t.Errorf("live append/replay admission receipts differ:\nlive %v\nreplay %v", live, replayed)
				}
				result, err = EnsureProjectionFresh(root, testProjectMigrationsFS(t))
				if err != nil || result.Decision != fiddb.ProjectionFresh || result.ReplayStats.EventsReplayed != 0 || len(result.ChangedFiles) != 0 {
					t.Fatalf("post-append freshness = %+v/%v, want fresh with no replay or changed files", result, err)
				}
			})
		}
	}
}
