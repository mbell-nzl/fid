package journal

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
)

func TestReplayCurrentPriorLine(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"replay", "rebuild", "freshen", "verify"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, admissionPrefix(), mode)
			// The observation's captured prior requires an Artifact which is
			// absent here. Blank lines make physical and Event counts differ.
			event := artifactAvailabilityEvent(t)
			raw, err := MarshalCanonicalJSON(event)
			if err != nil {
				t.Fatal(err)
			}
			data := append(bytes.Clone(w.prefix), []byte("\n \r\n")...)
			data = append(append(data, raw...), '\n')
			if err := os.WriteFile(w.file, data, 0600); err != nil {
				t.Fatal(err)
			}
			if mode == "verify" {
				findings, verifyErr := ValidateJournal(w.journal, testProjectMigrationsFS(t))
				if verifyErr != nil || len(findings) != 1 {
					t.Fatalf("verify = %v, %v", findings, verifyErr)
				}
				err = findings[0]
			} else {
				err = w.replayStored(t, mode)
			}
			var conflict *PreconditionConflictError
			if !errors.As(err, &conflict) || conflict.File != filepath.ToSlash(w.file) || conflict.Line != 6 || conflict.EventID != event.EventID {
				t.Fatalf("%s = %v, want current prior conflict at physical line 6", mode, err)
			}
			conn := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
			defer closeProjectDB(t, conn)
			var count int
			if err := conn.QueryRow(`SELECT count(*) FROM idempotency_results WHERE operation_scope='artifact.verify:project-1'`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("failed Event left %d retry rows: %v", count, err)
			}
		})
	}
}
