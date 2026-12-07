package journal

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
)

func TestFreshReadsUnterminatedCheckpointMatchesReplay(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		separator string
		append    bool
	}{
		{name: "unchanged EOF"},
		{name: "newline only", separator: "\n"},
		{name: "concatenated Event", append: true},
		{name: "terminated then Event", separator: "\n", append: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, admissionPrefix(), "freshen")
			prefix := bytes.TrimSuffix(w.prefix, []byte("\n"))
			if err := os.WriteFile(w.file, prefix, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := RebuildWorkspace(w.root, testProjectMigrationsFS(t)); err != nil {
				t.Fatal(err)
			}
			before := stateProjection(t, w.root)
			pending := []byte(tc.separator)
			if tc.append {
				raw, err := MarshalCanonicalJSON(admissionLaneRaise())
				if err != nil {
					t.Fatal(err)
				}
				pending = append(append(pending, raw...), '\n')
			}
			if err := os.WriteFile(w.file, append(bytes.Clone(prefix), pending...), 0600); err != nil {
				t.Fatal(err)
			}
			result, got := EnsureProjectionFresh(w.root, testProjectMigrationsFS(t))
			full := openReplayDB(t, filepath.Join(t.TempDir(), "full.sqlite"))
			defer closeProjectDB(t, full)
			_, want := ReplayJournal(full, w.journal, nil)
			if tc.append && tc.separator == "" {
				var corrupt *CorruptJournalError
				if !errors.As(want, &corrupt) || corrupt.Line != 3 || !strings.Contains(want.Error(), "invalid character '{' after top-level value") {
					t.Fatalf("replay refusal = %v, want concatenated JSON at line 3", want)
				}
			}
			if (got == nil) != (want == nil) || got != nil && got.Error() != want.Error() {
				t.Fatalf("freshness/replay = %+v/%v / %v", result, got, want)
			}
			if got != nil {
				if !reflect.DeepEqual(before, stateProjection(t, w.root)) {
					t.Fatal("refusal changed the installed projection")
				}
				return
			}
			if len(pending) == 0 && (result.Decision != fiddb.ProjectionFresh || result.ReplayStats.EventsReplayed != 0) {
				t.Fatalf("unchanged EOF = %+v, want fresh with no applied Events", result)
			}
			conn := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
			defer closeProjectDB(t, conn)
			if !reflect.DeepEqual(currentProjectionSnapshot(t, conn), currentProjectionSnapshot(t, full)) {
				t.Fatalf("freshness/replay projections differ:\nfreshness %v\nreplay %v", admissionTables(t, conn), admissionTables(t, full))
			}
		})
	}
}

func TestFreshReadsWhitespaceTailMatchesReplay(t *testing.T) {
	t.Parallel()
	for _, layout := range []string{"checkpoint newline", "checkpoint EOF", "later newline", "later EOF"} {
		t.Run(layout, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				name string
				tail []byte
				bad  bool
			}{
				{"over budget", bytes.Repeat([]byte(" "), journalLineBudget), true},
				{"first refused length", bytes.Repeat([]byte("\r"), journalLineBudget-1), true},
				{"last admitted length", bytes.Repeat([]byte("\t"), journalLineBudget-2), false},
				{"multiple admitted lines", bytes.Join([][]byte{bytes.Repeat([]byte(" "), journalLineBudget/2+1), bytes.Repeat([]byte("\t"), journalLineBudget/2+1)}, []byte("\n")), false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					w := newAdmissionWorkspace(t, admissionPrefix(), "freshen")
					path, prefix, line := w.file, bytes.Clone(w.prefix), 4
					if strings.HasPrefix(layout, "later") {
						path, prefix, line = filepath.Join(w.journal, "2026-11-11.jsonl"), nil, 1
					}
					tail := bytes.Clone(tc.tail)
					if strings.HasSuffix(layout, "newline") {
						tail = append(tail, '\n')
					}
					if err := os.WriteFile(path, append(prefix, tail...), 0600); err != nil {
						t.Fatal(err)
					}
					before := stateProjection(t, w.root)
					result, got := EnsureProjectionFresh(w.root, testProjectMigrationsFS(t))
					full := openReplayDB(t, filepath.Join(t.TempDir(), "full.sqlite"))
					defer closeProjectDB(t, full)
					_, want := ReplayJournal(full, w.journal, nil)
					var corrupt *CorruptJournalError
					if tc.bad && (!errors.As(want, &corrupt) || corrupt.File != filepath.ToSlash(path) || corrupt.Line != line || corrupt.Err.Error() != "line exceeds the journal's 1 MiB line budget") {
						t.Fatalf("replay refusal = %v, want line budget refusal at %s:%d", want, path, line)
					}
					if !tc.bad && want != nil {
						t.Fatalf("replay refused valid whitespace: %v", want)
					}
					if (got == nil) != (want == nil) || got != nil && got.Error() != want.Error() {
						t.Fatalf("freshness/replay = %+v/%v / %v", result, got, want)
					}
					if got != nil && !reflect.DeepEqual(before, stateProjection(t, w.root)) {
						t.Fatal("refusal changed the installed projection")
					}
					if got == nil && (result.Decision != fiddb.ProjectionFresh || result.ReplayStats.EventsReplayed != 0) {
						t.Fatalf("valid blank tail = %+v, want fresh with no applied Events", result)
					}
				})
			}
		})
	}
}
