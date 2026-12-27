package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestUnacceptedBuildRefusesLinkedLedgerMembers(t *testing.T) { //nolint:paralleltest // Protect this isolated project via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	for _, row := range []struct {
		name, member string
	}{
		{"journal directory", config.JournalDirName},
		{"dated journal file", ""},
		{"projection", config.DatabaseFileName},
		{"config", config.ConfigFileName},
		{"missing WAL sidecar", config.DatabaseFileName + "-wal"},
	} {
		t.Run(row.name, func(t *testing.T) {
			// Each subtest has its own original and copy, even on failure.
			workspace := clonePristineWorkspace(t)
			copyRoot := clonePristineWorkspace(t)
			ledger := config.LedgerDir(workspace)
			id, err := config.ReadProjectIdentity(workspace)
			if err != nil {
				t.Fatal(err)
			}
			member := row.member
			if member == "" {
				entries, err := os.ReadDir(filepath.Join(ledger, config.JournalDirName))
				if err != nil || len(entries) == 0 {
					t.Fatalf("journal files: %v, %v", entries, err)
				}
				member = filepath.Join(config.JournalDirName, entries[0].Name())
			}
			copyLedger := config.LedgerDir(copyRoot)
			alias := filepath.Join(copyLedger, member)
			if err := os.RemoveAll(alias); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(ledger, member), alias); err != nil {
				t.Fatal(err)
			}
			protectTestLedgers(t, configHome, []string{ledger}, []string{id})
			before := grammarTree(t, ledger)
			for _, args := range [][]string{
				{"status"},
				{"issue", "create", "--kind", "task", "--title", "Must not be written", "--actor", "human:mark", "--idempotency-key", "linked-member"},
				{"rebuild"},
			} {
				result := grammarExecute(copyRoot, append([]string{"--json"}, args...)...)
				if result.err == nil || cli.ExitCode(result.err) != 4 || result.stdout != "" || !strings.Contains(result.stderr, protectedRevision) ||
					!strings.Contains(result.stderr, "unaccepted-build") {
					t.Errorf("expected protected member refusal for %v, got %#v", args, result)
				}
				if !reflect.DeepEqual(before, grammarTree(t, ledger)) {
					t.Fatalf("%v changed protected ledger files", args)
				}
			}
		})
	}
}

func TestUnacceptedBuildRefusesCopyOfProtectedJournalLink(t *testing.T) { //nolint:paralleltest // Protect this isolated project via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	original := clonePristineWorkspace(t)
	ledger := config.LedgerDir(original)
	id, err := config.ReadProjectIdentity(original)
	if err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(t.TempDir(), "external-journal")
	if err := os.Rename(filepath.Join(ledger, config.JournalDirName), shared); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, filepath.Join(ledger, config.JournalDirName)); err != nil {
		t.Fatal(err)
	}
	// In a link-preserving copy both journal directory entries point
	// at the same external files, outside either ledger directory.
	copied := t.TempDir()
	cloneWorkspaceTreeInto(t, original, copied)
	if err := gittest.CheckRepository(copied); err != nil {
		t.Fatal(err)
	}
	protectTestLedgers(t, configHome, []string{ledger}, []string{id})
	before := grammarTree(t, shared)
	projection := filepath.Join(ledger, config.DatabaseFileName)
	projectionBefore, err := os.ReadFile(projection)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"status"},
		{"issue", "create", "--kind", "task", "--title", "Rehearsal only", "--actor", "human:mark", "--idempotency-key", "shared-journal"},
		{"rebuild"},
	} {
		result := grammarExecute(copied, append([]string{"--json"}, args...)...)
		if result.err == nil || cli.ExitCode(result.err) != 4 || result.stdout != "" ||
			!strings.Contains(result.stderr, "unaccepted-build") || !strings.Contains(result.stderr, protectedRevision) {
			t.Errorf("expected refusal for %v, got %#v", args, result)
		}
		if !reflect.DeepEqual(before, grammarTree(t, shared)) {
			t.Fatal("rehearsal changed the shared journal")
		}
		if after, err := os.ReadFile(projection); err != nil || !reflect.DeepEqual(projectionBefore, after) {
			t.Fatalf("rehearsal changed the original projection: %v", err)
		}
	}
	independent := clonePristineWorkspace(t)
	result := grammarExecute(independent, "--json", "issue", "create", "--kind", "task", "--title", "Independent rehearsal", "--actor", "human:mark", "--idempotency-key", "independent-rehearsal")
	if result.err != nil || !strings.Contains(result.stdout, `"ok":true`) {
		t.Fatalf("independent copy refused: %#v", result)
	}
	if !reflect.DeepEqual(before, grammarTree(t, shared)) {
		t.Fatal("independent rehearsal changed the shared journal")
	}
}

func TestUnacceptedBuildRefusesHardlinkedLedgerMembers(t *testing.T) { //nolint:paralleltest // Protect isolated projects via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	for _, row := range []struct{ name, member string }{
		{"dated journal", config.JournalDirName},
		{"projection", config.DatabaseFileName},
	} {
		t.Run(row.name, func(t *testing.T) {
			workspace, copied := clonePristineWorkspace(t), clonePristineWorkspace(t)
			ledger, copyLedger := config.LedgerDir(workspace), config.LedgerDir(copied)
			id, err := config.ReadProjectIdentity(workspace)
			if err != nil {
				t.Fatal(err)
			}
			members := []string{row.member}
			if row.member == config.JournalDirName {
				entries, err := os.ReadDir(filepath.Join(ledger, row.member))
				if err != nil || len(entries) == 0 {
					t.Fatalf("journal files: %v, %v", entries, err)
				}
				members = nil
				for _, entry := range entries {
					members = append(members, filepath.Join(row.member, entry.Name()))
				}
			}
			for _, member := range members {
				alias := filepath.Join(copyLedger, member)
				if err := os.Remove(alias); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(filepath.Join(ledger, member), alias); err != nil {
					t.Fatal(err)
				}
			}
			protectTestLedgers(t, configHome, []string{ledger}, []string{id})
			before, copyBefore := grammarTree(t, ledger), grammarTree(t, copyLedger)
			for _, args := range [][]string{
				{"issue", "create", "--kind", "task", "--title", "Must not be written", "--actor", "human:mark", "--idempotency-key", "hard-link-member"},
				{"status"},
				{"rebuild"},
			} {
				result := grammarExecute(copied, append([]string{"--json"}, args...)...)
				if result.err == nil || cli.ExitCode(result.err) != 4 || result.stdout != "" ||
					!strings.Contains(result.stderr, "unaccepted-build") || !strings.Contains(result.stderr, protectedRevision) {
					t.Errorf("expected hard-linked member refusal for %v, got %#v", args, result)
				}
				if !reflect.DeepEqual(before, grammarTree(t, ledger)) || !reflect.DeepEqual(copyBefore, grammarTree(t, copyLedger)) {
					t.Fatalf("%v changed the original or copied ledger", args)
				}
			}
			independent := clonePristineWorkspace(t)
			// Two links to an independent member are safe. Its inode is
			// different even though the initial contents match the original.
			if err := os.Link(filepath.Join(config.LedgerDir(independent), config.ConfigFileName), filepath.Join(t.TempDir(), "config")); err != nil {
				t.Fatal(err)
			}
			result := grammarExecute(independent, "--json", "issue", "create", "--kind", "task", "--title", "Independent copy", "--actor", "human:mark", "--idempotency-key", "independent-copy")
			if result.err != nil || !strings.Contains(result.stdout, `"ok":true`) {
				t.Fatalf("independent copy refused: %#v", result)
			}
			if !reflect.DeepEqual(before, grammarTree(t, ledger)) {
				t.Fatal("independent copy changed protected files")
			}
		})
	}
}

func TestUnacceptedBackupRefusesLinkedJournalBeforeAttempt(t *testing.T) {
	t.Parallel()
	fixture := newBackupFixture(t)
	workspace, id := fixture.project()
	copied, _ := fixture.project()
	fixture.setTarget(fixture.target)
	decodeBackupSuccess(t, fixture.backup(workspace, "--json"))
	ledger := config.LedgerDir(workspace)
	copiedLedger := config.LedgerDir(copied)
	alias := filepath.Join(copiedLedger, config.JournalDirName)
	if err := os.RemoveAll(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(ledger, config.JournalDirName), alias); err != nil {
		t.Fatal(err)
	}
	protectTestLedgers(t, fixture.configHome, []string{ledger}, []string{id})
	before, cache := grammarTree(t, ledger), grammarTree(t, fixture.cacheHome)
	commit := fixture.targetMain()
	result := fixture.backup(copied, "--json")
	if result.err == nil || cli.ExitCode(result.err) != 4 || result.stdout != "" ||
		!strings.Contains(result.stderr, "unaccepted-build") || !strings.Contains(result.stderr, protectedRevision) {
		t.Errorf("expected build refusal before backup attempt, got %#v", result)
	}
	if _, err := os.Stat(filepath.Join(copiedLedger, "backups.jsonl")); !os.IsNotExist(err) {
		t.Errorf("refused backup recorded an attempt: %v", err)
	}
	if fixture.targetMain() != commit || !reflect.DeepEqual(before, grammarTree(t, ledger)) ||
		!reflect.DeepEqual(cache, grammarTree(t, fixture.cacheHome)) {
		t.Fatal("refused backup changed the original, backup cache or remote tip")
	}
}

func TestExportUsesResolvedArchiveParent(t *testing.T) { //nolint:paralleltest // Protect the original while exporting and importing its independent copy.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	original := clonePristineWorkspace(t)
	ledger := config.LedgerDir(original)
	id, err := config.ReadProjectIdentity(original)
	if err != nil {
		t.Fatal(err)
	}
	copied := clonePristineWorkspace(t)
	target := gittest.NewWorkspace(t)
	actualParent := t.TempDir()
	for _, name := range []string{"child", "nested"} {
		if err := os.Mkdir(filepath.Join(actualParent, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(t.TempDir(), "recent")
	if err := os.Symlink(filepath.Join(actualParent, "child"), alias); err != nil {
		t.Fatal(err)
	}
	path := alias + "/../nested/recovery.zip"
	// The lexical parent of path does not exist. Both the scratch files
	// and the final archive must use the actual, resolved parent.
	protectTestLedgers(t, configHome, []string{ledger}, []string{id})
	before := grammarTree(t, ledger)
	for _, args := range [][]string{
		{"export", "create", path},
		{"export", "validate", path},
		{"export", "import", path, "--repository", target, "--idempotency-key", "safe-alias"},
	} {
		result := grammarExecute(copied, append([]string{"--json"}, args...)...)
		if result.err != nil || !strings.Contains(result.stdout, `"ok":true`) {
			t.Fatalf("safe archive alias %v: %#v", args, result)
		}
		if args[1] != "import" && !strings.Contains(result.stdout, path) {
			t.Fatalf("receipt did not retain the supplied archive path: %s", result.stdout)
		}
	}
	if _, err := os.Stat(filepath.Join(actualParent, "nested", "recovery.zip")); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, grammarTree(t, ledger)) {
		t.Fatal("safe archive operations changed the protected ledger")
	}
}

func TestExportCreateAndImportStillRejectBlankArchivePath(t *testing.T) { //nolint:paralleltest // Relative archive paths depend on the process's current directory.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	workspace := clonePristineWorkspace(t)
	directory := t.TempDir()
	t.Chdir(directory)
	path := " "
	if result := grammarExecute(workspace, "--json", "export", "create", path); result.err == nil {
		t.Errorf("blank archive name was accepted for creation: %#v", result)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("blank path creation left a file: %v", err)
	}
	if result := grammarExecute(workspace, "--json", "export", "create", filepath.Join(directory, path)); result.err != nil {
		t.Fatalf("prepare archive using its nonblank absolute path: %#v", result)
	}
	target := gittest.NewWorkspace(t)
	result := grammarExecute(workspace, "--json", "export", "import", path, "--repository", target, "--idempotency-key", "blank-archive")
	if result.err == nil {
		t.Errorf("blank archive name was accepted for import: %#v", result)
	}
	if _, err := os.Lstat(config.LedgerDir(target)); !os.IsNotExist(err) {
		t.Errorf("blank path import installed a ledger: %v", err)
	}
	if result := grammarExecute(workspace, "--json", "export", "validate", path); result.err != nil {
		t.Fatalf("validation of an existing relative file failed: %#v", result)
	}
}

func TestUnacceptedExportRefusesSymlinkThenParentTraversal(t *testing.T) { //nolint:paralleltest // Protect this isolated project via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	protected := clonePristineWorkspace(t)
	copied := clonePristineWorkspace(t)
	ledger := config.LedgerDir(protected)
	id, err := config.ReadProjectIdentity(protected)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(ledger, "recovery.zip")
	if result := grammarExecute(protected, "--json", "export", "create", archive); result.err != nil {
		t.Fatalf("prepare a valid archive: %#v", result)
	}
	target := gittest.NewWorkspace(t)
	alias := filepath.Join(t.TempDir(), "recent")
	if err := os.Symlink(filepath.Join(ledger, config.JournalDirName), alias); err != nil {
		t.Fatal(err)
	}
	// Joining with filepath.Join would remove the traversal before fid sees it.
	throughParent := alias + "/../"
	protectTestLedgers(t, configHome, []string{ledger}, []string{id})
	before, targetBefore := grammarTree(t, ledger), grammarTree(t, target)
	for _, args := range [][]string{
		{"export", "validate", throughParent + "recovery.zip"},
		{"export", "import", throughParent + "recovery.zip", "--repository", target, "--idempotency-key", "protected-import"},
		{"export", "create", throughParent + config.DatabaseFileName},
	} {
		t.Run(args[1], func(t *testing.T) {
			result := grammarExecute(copied, append([]string{"--json"}, args...)...)
			if result.err == nil || result.stdout != "" || !strings.Contains(result.stderr, protectedRevision) ||
				!strings.Contains(result.stderr, "unaccepted-build") {
				t.Errorf("expected protected path refusal for %v, got %#v", args, result)
			}
			if !reflect.DeepEqual(before, grammarTree(t, ledger)) || !reflect.DeepEqual(targetBefore, grammarTree(t, target)) {
				t.Fatal("refused export changed protected files or the import target")
			}
		})
	}
}

func TestUnacceptedBuildRefusesProtectedExplicitInputFiles(t *testing.T) { //nolint:paralleltest // Protect this isolated project via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	workspace := clonePristineWorkspace(t)
	copied := clonePristineWorkspace(t)
	ledger := config.LedgerDir(workspace)
	id, err := config.ReadProjectIdentity(workspace)
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(ledger, config.ConfigFileName)
	alias := filepath.Join(t.TempDir(), "input")
	if err := os.Symlink(input, alias); err != nil {
		t.Fatal(err)
	}
	hardlink := filepath.Join(t.TempDir(), "hardlink")
	if err := os.Link(input, hardlink); err != nil {
		t.Fatal(err)
	}
	directoryAlias := filepath.Join(t.TempDir(), "recent")
	if err := os.Symlink(filepath.Join(ledger, config.JournalDirName), directoryAlias); err != nil {
		t.Fatal(err)
	}
	protectTestLedgers(t, configHome, []string{ledger}, []string{id})
	before := grammarTree(t, ledger)
	copyBefore := grammarTree(t, config.LedgerDir(copied))
	for _, path := range []string{input, alias, hardlink, directoryAlias + "/../" + config.ConfigFileName} {
		for _, args := range protectedInputCommands(path) {
			result := grammarExecute(copied, append([]string{"--json"}, args...)...)
			if result.err == nil || cli.ExitCode(result.err) != 4 || result.stdout != "" ||
				!strings.Contains(result.stderr, protectedRevision) || !strings.Contains(result.stderr, "unaccepted-build") {
				t.Errorf("expected build refusal for %v, got %#v", args, result)
			}
		}
	}
	if !reflect.DeepEqual(before, grammarTree(t, ledger)) || !reflect.DeepEqual(copyBefore, grammarTree(t, config.LedgerDir(copied))) {
		t.Fatal("refused input changed either ledger")
	}
}

func protectedInputCommands(path string) [][]string {
	return [][]string{
		{"artifact", "verify", "--input", path, "--actor", "human:mark", "--idempotency-key", "protected-input"},
		{"review", "record", "FID-aaaaaa", "--input", path, "--actor", "agent:reviewer", "--idempotency-key", "protected-input"},
		{"usage", "record", "--tool-output", path, "--tool", "codex", "--hold", "HLD-aaaaaa", "--actor", "agent:builder", "--idempotency-key", "protected-input"},
	}
}
