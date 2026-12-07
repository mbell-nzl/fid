package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupRefusesHistoryMissingTheFoldersTerminalEvent(t *testing.T) {
	t.Parallel()
	for _, diverged := range []bool{false, true} {
		name := "older restore"
		if diverged {
			name = "divergent restore"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := newBackupFixture(t)
			original, id := fixture.project()
			fixture.setTarget(fixture.target)
			runFIDCommand(t, original, "issue", "create", "--kind", "task", "--title", "Before restoring", "--actor", "agent:developer")
			decodeBackupSuccess(t, fixture.backup(original, "--json"))
			restored := fixture.restoreWorkspace(id)
			decodeRestoreSuccess(t, fixture.restore(restored, "--json"))
			runFIDCommand(t, original, "issue", "create", "--kind", "task", "--title", "Original continues", "--actor", "agent:developer")
			written, _ := decodeBackupSuccess(t, fixture.backup(original, "--json"))
			if diverged {
				runFIDCommand(t, restored, "issue", "create", "--kind", "task", "--title", "Restored copy continues", "--actor", "agent:developer")
				// Equal Event IDs and counts cannot prove ancestry: the contents
				// of the last Event differ on the two copies.
				if got, want := mustReadLastJournalEvent(t, restored).EventID, mustReadLastJournalEvent(t, original).EventID; got != want {
					t.Fatalf("terminal IDs = %s and %s, want equal IDs", got, want)
				}
			}
			before := mustReadJournal(t, restored)
			failure := decodeBackupFailure(t, fixture.backup(restored, "--json"), 4)
			if failure.Code != "repository-unavailable" || failure.Details["reason"] != "different-ledger" ||
				!strings.Contains(failure.Details["detail"].(string), *written.TerminalEventHash) {
				t.Fatalf("failure = %+v, want different-ledger naming the missing terminal Event", failure)
			}
			if fixture.targetMain() != *written.Commit || !bytes.Equal(before, mustReadJournal(t, restored)) {
				t.Fatal("refused backup changed the target or the local journal")
			}
			assertDifferentLedgerRecords(t, restored, id, 1)
			decodeBackupSuccess(t, fixture.backup(original, "--json"))
		})
	}
}

func TestBackupAcceptsAnExtensionOfRestoredHistory(t *testing.T) {
	t.Parallel()
	fixture := newBackupFixture(t)
	original, id := fixture.project()
	fixture.setTarget(fixture.target)
	runFIDCommand(t, original, "issue", "create", "--kind", "task", "--title", "Before restoring", "--actor", "agent:developer")
	written, _ := decodeBackupSuccess(t, fixture.backup(original, "--json"))
	restored := fixture.restoreWorkspace(id)
	decodeRestoreSuccess(t, fixture.restore(restored, "--json"))
	// The saved terminal Event is in a numbered piece; the extension goes
	// into a dated file. Ancestry must search both forms of journal history.
	runFIDCommand(t, restored, "issue", "create", "--kind", "task", "--title", "After restoring", "--actor", "agent:developer")
	updated, _ := decodeBackupSuccess(t, fixture.backup(restored, "--json"))
	if updated.Outcome != "pushed" || *updated.EventCount != *written.EventCount+1 ||
		*updated.TerminalEventHash == *written.TerminalEventHash || *updated.Commit != fixture.targetMain() {
		t.Fatalf("extension = %+v, want a push extending %+v", updated, written)
	}
	unchanged, _ := decodeBackupSuccess(t, fixture.backup(restored, "--json"))
	if unchanged.Outcome != "unchanged" || *unchanged.Commit != *updated.Commit {
		t.Fatalf("repeat = %+v, want unchanged at %s", unchanged, *updated.Commit)
	}
}

func TestBackupRefusesAFolderWithoutTerminalEvidence(t *testing.T) {
	t.Parallel()
	for _, terminal := range []string{"", "sha256:" + strings.Repeat("a", 64)} {
		t.Run(terminal, func(t *testing.T) {
			t.Parallel()
			fixture := newBackupFixture(t)
			workspace, id := fixture.project()
			fixture.setTarget(fixture.target)
			decodeBackupSuccess(t, fixture.backup(workspace, "--json"))
			manifest := targetFolderManifest(fixture, id)
			manifest.TerminalEventHash = terminal
			payload, err := json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			fixture.targetGit("symbolic-ref", "HEAD", "refs/heads/main")
			planted := fixture.commitToTarget(map[string]string{filepath.Join(id, "backup.json"): string(payload)})
			failure := decodeBackupFailure(t, fixture.backup(workspace, "--json"), 4)
			if failure.Details["reason"] != "different-ledger" || fixture.targetMain() != planted {
				t.Fatalf("backup = %+v, want refusal with the target unchanged", failure)
			}
		})
	}
}
