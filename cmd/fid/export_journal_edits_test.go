package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestJournalEditsExportRebuildsProjection(t *testing.T) {
	t.Parallel()
	for _, malformed := range []bool{false, true} {
		for _, jsonMode := range []bool{false, true} {
			t.Run(fmt.Sprintf("malformed=%t/json=%t", malformed, jsonMode), func(t *testing.T) {
				t.Parallel()
				root := clonePristineWorkspace(t)
				created := executeCommandForTest(root, "--json", "label", "add", "edited-label", "--description", "Journal fixture", "--actor", "agent:test", "--idempotency-key", "edited-label")
				if created.err != nil {
					t.Fatalf("create label: %v %s", created.err, created.stderr)
				}
				changed := editExportJournal(t, root, malformed)
				before := snapshotWorkspacePersistence(t, root)
				archive := filepath.Join(t.TempDir(), "ledger.zip")
				args := []string{"export", "create", archive}
				if jsonMode {
					args = append([]string{"--json"}, args...)
				}
				response := executeCommandForTest(root, args...)
				if (response.err != nil) != malformed {
					t.Fatalf("export: %v stdout=%s stderr=%s", response.err, response.stdout, response.stderr)
				}
				if jsonMode {
					var envelope struct {
						Warnings []string `json:"warnings"`
					}
					if err := json.Unmarshal([]byte(response.stdout+response.stderr), &envelope); err != nil {
						t.Fatal(err)
					}
					if len(envelope.Warnings) != 1 || !strings.Contains(envelope.Warnings[0], changed) {
						t.Fatalf("warnings = %v", envelope.Warnings)
					}
				} else if !strings.Contains(response.stderr, houseFailureText("warning: applied journal file "+changed, changed)) {
					t.Fatalf("missing warning: %s", response.stderr)
				}
				after := snapshotWorkspacePersistence(t, root)
				if !reflect.DeepEqual(before.journal, after.journal) {
					t.Fatal("export changed journal bytes")
				}
				if malformed {
					if !before.equal(after) {
						t.Fatal("refusal changed projection")
					}
					if _, err := os.Stat(archive); !os.IsNotExist(err) {
						t.Fatalf("refusal created archive: %v", err)
					}
					return
				}
				conn, err := fiddb.Open(filepath.Join(config.LedgerDir(root), "fid.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				defer closeCommandDB(t, conn)
				var actual string
				if err := conn.QueryRow(`SELECT description FROM labels WHERE name='edited-label'`).Scan(&actual); err != nil {
					t.Fatal(err)
				}
				if actual != "JOURNAL fixture" {
					t.Fatalf("projection description = %q despite rebuild warning", actual)
				}
				if _, err := os.Stat(archive); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func editExportJournal(t *testing.T, root string, malformed bool) string {
	t.Helper()
	for _, path := range mustJournalPaths(t, root) {
		raw := mustReadCommandFile(t, path)
		edited := bytes.ReplaceAll(raw, []byte("Journal fixture"), []byte("JOURNAL fixture"))
		if bytes.Equal(raw, edited) {
			continue
		}
		if malformed {
			edited = append([]byte("{broken}\n"), raw...)
		}
		if err := os.WriteFile(path, edited, 0600); err != nil {
			t.Fatal(err)
		}
		return gittest.ResolvedPath(t, path)
	}
	t.Fatal("no editable Event-v2 label")
	return ""
}
