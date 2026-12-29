package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/backup"
	"github.com/mbell-nzl/fid/internal/config"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestBackupValidationInterval(t *testing.T) {
	t.Parallel()
	fixture := newBackupFixture(t)
	root, _ := fixture.project()
	fixture.setTarget(fixture.target)
	now := time.Now().UTC()
	run := func(want string) {
		t.Helper()
		record, path, err := backup.Run(backup.Options{
			WorkspaceRoot: root, Environment: fixture.env, MigrationsFS: fidmigrations.FS,
			Now: func() time.Time { return now },
		})
		if err != nil {
			t.Fatal(err)
		}
		payload, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(payload, &fields); err != nil {
			t.Fatal(err)
		}
		if fields["validation"] != want {
			t.Fatalf("backup validation = %v, want %s", fields["validation"], want)
		}
		data, err := os.ReadFile(path)
		if err != nil || !strings.HasSuffix(string(data), string(payload)+"\n") {
			t.Fatalf("backup record does not contain result: %v", err)
		}
	}
	run("full")
	now = now.Add(23 * time.Hour)
	runFIDCommand(t, root, "issue", "create", "--kind", "task", "--title", "New Event", "--actor", "agent:developer")
	run("incremental")
	now = now.Add(time.Hour)
	run("incremental")
	now = now.Add(time.Nanosecond)
	run("full")
	now = now.Add(time.Hour)
	run("incremental")
	// A validation that is no longer recorded cannot authorize reuse.
	if err := os.Remove(filepath.Join(config.LedgerDir(root), backup.RecordFileName)); err != nil {
		t.Fatal(err)
	}
	run("full")
	run("incremental")
	// A missing cache must be harmless and force another complete check.
	if err := os.RemoveAll(filepath.Dir(fixture.clone())); err != nil {
		t.Fatal(err)
	}
	run("full")
}

func TestBackupRevalidatesAnEditedPrefix(t *testing.T) {
	t.Parallel()
	fixture := newBackupFixture(t)
	root, _ := fixture.project()
	fixture.setTarget(fixture.target)
	runFIDCommand(t, root, "label", "add", "edited-label", "--description", "Journal fixture", "--actor", "agent:test", "--idempotency-key", "edited-label")
	runFIDCommand(t, root, "issue", "create", "--kind", "task", "--title", "Preserved terminal", "--actor", "agent:developer")
	decodeBackupSuccess(t, fixture.backup(root, "--json"))
	// Keep the file's size and timestamp. Even if freshness has not noticed,
	// incremental backup must detect the changed bytes of an earlier Event.
	var editedPath string
	for _, path := range mustJournalPaths(t, root) {
		before := mustReadCommandFile(t, path)
		edited := strings.ReplaceAll(string(before), "Journal fixture", "JOURNAL fixture")
		if edited == string(before) {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
		editedPath = path
		break
	}
	if editedPath == "" {
		t.Fatal("missing edit fixture")
	}
	edited := mustReadJournal(t, root)
	result := fixture.backup(root, "--json")
	if result.err != nil {
		t.Fatalf("backup rejected a valid edited prefix: %v %s", result.err, result.stderr)
	}
	if !strings.Contains(result.stdout, `"validation":"full"`) {
		t.Fatalf("backup did not fully check the edited prefix: %s", result.stdout)
	}
	// The pushed archive must be restorable even after a same-size edit.
	id, err := config.ReadProjectIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	restored := fixture.restoreWorkspace(id)
	decodeRestoreSuccess(t, fixture.restore(restored, "--json"))
	if got := mustReadJournal(t, restored); string(got) != string(edited) {
		t.Fatal("restored journal differs from edited source")
	}
}
