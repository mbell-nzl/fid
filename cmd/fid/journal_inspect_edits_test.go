package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
)

func TestJournalInspectEditedHistoryWarningMatchesProjection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		missing bool
	}{
		{name: "edited event"},
		{name: "missing event", missing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := clonePristineWorkspace(t)
			created := executeCommandForTest(root, "label", "add", "edited-label", "--description", "Journal fixture", "--actor", "agent:test", "--idempotency-key", "edited-label")
			if created.err != nil {
				t.Fatalf("create label: %v %s", created.err, created.stderr)
			}
			event := mustReadLastJournalEvent(t, root)
			changed := editExportJournal(t, root, false)
			eventID := event.EventID
			if tc.missing {
				eventID = "EVT-20260606-999999"
			}
			response := executeCommandForTest(root, "journal", "inspect", eventID)
			if (response.err != nil) != tc.missing {
				t.Fatalf("inspect: %v %s", response.err, response.stderr)
			}
			if !tc.missing {
				var inspected journalInspectOutput
				if err := json.Unmarshal([]byte(response.stdout), &inspected); err != nil {
					t.Fatal(err)
				}
				if inspected.EventID != event.EventID || inspected.Hash == mustCommandEventHash(t, event) ||
					!strings.Contains(response.stdout, "JOURNAL fixture") {
					t.Fatalf("inspection did not return edited event: %+v", inspected)
				}
			} else if response.stdout != "" || !strings.Contains(response.stderr, "not found") {
				t.Fatalf("missing event: stdout=%q stderr=%q", response.stdout, response.stderr)
			}

			conn, err := fiddb.Open(filepath.Join(config.LedgerDir(root), "fid.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer closeCommandDB(t, conn)
			var description string
			if err := conn.QueryRow(`SELECT description FROM labels WHERE name='edited-label'`).Scan(&description); err != nil {
				t.Fatal(err)
			}
			if description != "Journal fixture" {
				t.Fatalf("projection description = %q, want original value after direct journal inspection", description)
			}
			warning := houseFailureText("warning: applied journal file "+changed+" changed; projection needs rebuilding\n", changed)
			if !strings.HasPrefix(response.stderr, warning) || (!tc.missing && response.stderr != warning) {
				t.Fatalf("stderr = %q, want warning %q matching unchanged projection", response.stderr, warning)
			}
		})
	}
}
