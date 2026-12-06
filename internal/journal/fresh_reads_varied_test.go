package journal

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
)

func TestFreshReadsReplayCatchUpVariedLines(t *testing.T) {
	t.Parallel()
	for _, layout := range []string{"whitespace", "EOF", "pieces", "new date"} {
		t.Run(layout, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, admissionPrefix(), "freshen")
			// A legacy undated ID, a dated legacy Event, then a current
			// update: independent identity, per-date and aggregate state.
			legacy := writerRoleEvent("EVT-undated")
			dated := writerRoleEvent("EVT-20261111-000001")
			current := admissionLaneRaise()
			var pending bytes.Buffer
			pending.WriteString("\n \r\n")
			for _, e := range []Event{legacy, dated, current} {
				raw, err := MarshalCanonicalJSON(e)
				if err != nil {
					t.Fatal(err)
				}
				pending.WriteString(" \t")
				pending.Write(raw)
				pending.WriteString("\r\n\n")
			}
			data := pending.Bytes()
			if layout == "EOF" {
				data = bytes.TrimRight(data, "\r\n")
			}
			path := w.file
			prefix := w.prefix
			if layout == "pieces" || layout == "new date" {
				if layout == "pieces" {
					if err := os.Rename(w.file, filepath.Join(w.journal, "00000001.jsonl")); err != nil {
						t.Fatal(err)
					}
					if _, err := RebuildWorkspace(w.root, testProjectMigrationsFS(t)); err != nil {
						t.Fatal(err)
					}
				}
				path = filepath.Join(w.journal, "2026-11-11.jsonl")
				prefix = nil
			}
			if err := os.WriteFile(path, append(bytes.Clone(prefix), data...), 0600); err != nil {
				t.Fatal(err)
			}
			result, err := EnsureProjectionFresh(w.root, testProjectMigrationsFS(t))
			if err != nil || result.ReplayStats.EventsReplayed != 3 {
				t.Fatalf("catch-up = %+v/%v", result, err)
			}
			conn := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
			defer closeProjectDB(t, conn)
			replay := openReplayDB(t, filepath.Join(t.TempDir(), "replay.sqlite"))
			defer closeProjectDB(t, replay)
			if _, err := ReplayJournal(replay, w.journal, nil); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(currentProjectionSnapshot(t, conn), currentProjectionSnapshot(t, replay)) {
				t.Fatal("replay/catch-up projections differ")
			}
		})
	}
}
