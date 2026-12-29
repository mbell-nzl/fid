package export

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
)

func backupOptionsForTest(t *testing.T, workspace string) BackupOptions {
	t.Helper()
	dir := t.TempDir()
	return BackupOptions{
		CreateOptions: CreateOptions{WorkspaceRoot: workspace, ArchivePath: filepath.Join(dir, "backup.zip")},
		MigrationsFS:  testMigrationsFS(t), CachePath: filepath.Join(dir, "validated.sqlite"),
		BuildDigest: "build-one", Now: time.Now().UTC(),
	}
}

func requireBackupValidation(t *testing.T, options *BackupOptions, want string) Summary {
	t.Helper()
	summary, checked, err := CreateBackup(*options)
	if err != nil {
		t.Fatal(err)
	}
	if checked.Mode != want || checked.CheckpointDigest == "" {
		t.Fatalf("validation = %+v, want %s with a checkpoint", checked, want)
	}
	options.CacheDigest = checked.CheckpointDigest
	return summary
}

func TestBackupValidationRequiresTheSameBuildAndIntactCheckpoint(t *testing.T) {
	t.Parallel()
	fixture := newExportSourceFixture(t, nil)
	options := backupOptionsForTest(t, fixture.workspace)
	requireBackupValidation(t, &options, "full")
	requireBackupValidation(t, &options, "incremental")
	options.BuildDigest = "build-two"
	requireBackupValidation(t, &options, "full")
	requireBackupValidation(t, &options, "incremental")
	// The running code must check the digest before opening a cached
	// projection. Make a change to the saved file without updating the receipt.
	file, err := os.OpenFile(options.CachePath, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := file.WriteString("damaged checkpoint")
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatalf("damage checkpoint: %v %v", writeErr, closeErr)
	}
	requireBackupValidation(t, &options, "full")
	requireBackupValidation(t, &options, "incremental")
}

func TestBackupValidationChecksNewEventsAgainstTheVerifiedPrefix(t *testing.T) {
	t.Parallel()
	fixture := newExportSourceFixture(t, nil)
	options := backupOptionsForTest(t, fixture.workspace)
	first := requireBackupValidation(t, &options, "full")
	created, err := issues.Create(issues.CreateOptions{WorkspaceRoot: fixture.workspace, MigrationsFS: options.MigrationsFS, Kind: "task", Title: "New task", Actor: "human:mark", IdempotencyKey: "create"})
	if err != nil {
		t.Fatal(err)
	}
	options.AncestorHash = first.TerminalEventHash
	// Even with the live projection unchanged, a canonical but invalid
	// new Event must fail archive validation, including its Effects and
	// references to earlier state.
	files, err := filepath.Glob(filepath.Join(config.LedgerDir(fixture.workspace), "journal", "*.jsonl"))
	if err != nil || len(files) == 0 {
		t.Fatalf("journal files: %v %v", files, err)
	}
	path := files[len(files)-1]
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*journal.Event)
	}{
		{"duplicate Event ID", func(e *journal.Event) {
			lines := bytes.Split(archiveContents(t, fixture.archive)["journal/00000001.jsonl"], []byte{'\n'})
			var genesis journal.Event
			if err := genesis.UnmarshalJSON(lines[0]); err != nil {
				t.Fatal(err)
			}
			e.EventID = genesis.EventID
		}},
		{"invalid reference", func(e *journal.Event) {
			if e.Aggregate.ID != created.ID {
				t.Fatalf("unexpected task %s", e.Aggregate.ID)
			}
			e.Aggregate.ID = "FID-forged"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed, _ := mutateArchiveEvent(t, original, "issue.created", tc.mutate)
			if err := os.WriteFile(path, changed, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := CreateBackup(options); err == nil {
				t.Fatal("invalid new Event was accepted for backup")
			}
			if _, err := Validate(ValidateOptions{ArchivePath: options.ArchivePath, MigrationsFS: options.MigrationsFS}); err == nil {
				t.Fatal("full archive validation accepted the invalid Event")
			}
		})
	}
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	summary, checked, err := CreateBackup(options)
	if err != nil || checked.Mode != "incremental" || !checked.ContainsAncestor || summary.EventCount != first.EventCount+1 {
		t.Fatalf("valid extension = %+v %+v %v", summary, checked, err)
	}
	ordinary := filepath.Join(t.TempDir(), "ordinary.zip")
	expected, err := Create(CreateOptions{WorkspaceRoot: fixture.workspace, ArchivePath: ordinary})
	if err != nil || expected.ArchiveDigest != summary.ArchiveDigest {
		t.Fatalf("backup archive differs from normal export: %+v %+v %v", expected, summary, err)
	}
	options.CacheDigest = checked.CheckpointDigest
	title := "Updated after checkpoint"
	if _, err := issues.Update(issues.UpdateOptions{WorkspaceRoot: fixture.workspace, MigrationsFS: options.MigrationsFS,
		ID: created.ID, Actor: "human:mark", IdempotencyKey: "update", Title: &title}); err != nil {
		t.Fatal(err)
	}
	requireBackupValidation(t, &options, "incremental")
}

func TestBackupValidationRejectsAnInvalidPreviouslyCheckedEvent(t *testing.T) {
	t.Parallel()
	fixture := newExportSourceFixture(t, func(t *testing.T, workspace string) string {
		t.Helper()
		created, err := issues.Create(issues.CreateOptions{WorkspaceRoot: workspace, MigrationsFS: testMigrationsFS(t), Kind: "task", Title: "Previously validated task", Actor: "human:mark", IdempotencyKey: "create"})
		if err != nil {
			t.Fatal(err)
		}
		return created.ID
	})
	options := backupOptionsForTest(t, fixture.workspace)
	// Include a second valid Event in the checked prefix. Changing the
	// first task leaves the previous terminal Event intact.
	if _, err := issues.Create(issues.CreateOptions{WorkspaceRoot: fixture.workspace, MigrationsFS: options.MigrationsFS, Kind: "task", Title: "Preserved terminal", Actor: "human:mark", IdempotencyKey: "second"}); err != nil {
		t.Fatal(err)
	}
	requireBackupValidation(t, &options, "full")
	if _, err := issues.Create(issues.CreateOptions{WorkspaceRoot: fixture.workspace, MigrationsFS: options.MigrationsFS, Kind: "task", Title: "Extension", Actor: "human:mark", IdempotencyKey: "extend"}); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(config.LedgerDir(fixture.workspace), "journal", "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	changed := false
	for _, path := range files {
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(original, []byte("Previously validated task")) {
			continue
		}
		altered, _ := mutateArchiveEvent(t, original, "issue.created", func(e *journal.Event) {
			e.Aggregate.ID = "FID-forged"
		})
		if err := os.WriteFile(path, altered, 0o600); err != nil {
			t.Fatal(err)
		}
		changed = true
		break
	}
	if !changed {
		t.Fatal("previously validated Event not found")
	}
	_, checked, err := CreateBackup(options)
	assertArchiveCheck(t, err, "reference-invalid")
	if checked.Mode != "full" || checked.CheckpointDigest != "" {
		t.Fatalf("invalid prefix returned validation %+v", checked)
	}
}
