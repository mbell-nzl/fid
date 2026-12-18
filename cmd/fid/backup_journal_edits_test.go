package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
)

func TestJournalEditsBackupRebuildsProjection(t *testing.T) { //nolint:paralleltest // The transport stub replaces PATH for exec.Command's git lookup.
	stubBackupPushForJournalEdits(t)
	for _, malformed := range []bool{false, true} {
		for _, jsonMode := range []bool{false, true} {
			t.Run(fmt.Sprintf("malformed=%t/json=%t", malformed, jsonMode), func(t *testing.T) {
				fixture := newBackupFixture(t)
				root, _ := fixture.project()
				fixture.setTarget(fixture.target)
				ledger := config.LedgerDir(root)
				pushMarker := filepath.Join(fixture.base, "stubbed-push")
				fixture.env = append(fixture.env, "FID_TEST_PUSH_MARKER="+pushMarker, "FID_TEST_JOURNAL_LOCK="+filepath.Join(ledger, "write.lock"))
				created := executeCommandForTest(root, "--json", "label", "add", "edited-label", "--description", "Journal fixture", "--actor", "agent:test", "--idempotency-key", "edited-label")
				if created.err != nil {
					t.Fatalf("create label: %v %s", created.err, created.stderr)
				}
				changed := editExportJournal(t, root, malformed)
				before := snapshotWorkspacePersistence(t, root)
				var args []string
				if jsonMode {
					args = []string{"--json"}
				}
				response := fixture.backup(root, args...)
				if (response.err != nil) != malformed {
					t.Fatalf("backup: %v stdout=%s stderr=%s", response.err, response.stdout, response.stderr)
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
					t.Fatal("backup changed journal bytes")
				}
				if fixture.targetMain() != "" {
					t.Fatal("transport stub allowed a real push")
				}
				records := backupRecords(t, root)
				if len(records) != 1 {
					t.Fatalf("backup records = %v", records)
				}
				if malformed {
					if !before.equal(after) {
						t.Fatal("refusal changed projection")
					}
					if records[0].Outcome != "failed" || records[0].Failure == nil || records[0].Failure.Kind != "export-failed" {
						t.Fatalf("malformed backup record = %+v", records[0])
					}
					if _, err := os.Stat(pushMarker); !os.IsNotExist(err) {
						t.Fatalf("refusal reached push: %v", err)
					}
					if _, err := os.Stat(filepath.Join(filepath.Dir(fixture.clone()), "export", "export.zip")); !os.IsNotExist(err) {
						t.Fatalf("refusal published archive: %v", err)
					}
					return
				}
				if records[0].Outcome != "pushed" {
					t.Fatalf("backup outcome = %s", records[0].Outcome)
				}
				if got := mustReadCommandFile(t, pushMarker); string(got) != "stubbed push without journal lock\n" {
					t.Fatalf("push marker = %q", got)
				}
				conn, err := fiddb.Open(filepath.Join(ledger, "fid.sqlite"))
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
			})
		}
	}
}

func stubBackupPushForJournalEdits(t *testing.T) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	// All git operations remain local. The only push is a successful no-op;
	// also prove transport commands run after releasing the journal lock.
	script := `#!/bin/sh
for arg do
  case "$arg" in
    ls-remote|fetch|push)
      if [ -e "$FID_TEST_JOURNAL_LOCK" ]; then
        echo 'transport holds journal lock' >&2
        exit 1
      fi
      ;;
  esac
  if [ "$arg" = push ]; then
    printf 'stubbed push without journal lock\n' > "$FID_TEST_PUSH_MARKER"
    exit 0
  fi
done
exec "$FID_TEST_REAL_GIT" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FID_TEST_REAL_GIT", git)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}
