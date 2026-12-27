package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

const protectedRevision = "1111111111111111111111111111111111111111"
const previousRevision = "2222222222222222222222222222222222222222"
const protectedDigest = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
const previousDigest = "sha256:2222222222222222222222222222222222222222222222222222222222222222"

// Write the on-disk installation record independently of the code that reads
// it; test binaries have no VCS stamp and cannot create an acceptance.
func protectTestLedgers(t *testing.T, configHome string, ledgers, folders []string) {
	t.Helper()
	record, err := json.Marshal(map[string]any{
		"current": protectedRevision, "previous": previousRevision,
		"current_digest": protectedDigest, "previous_digest": previousDigest,
		"ledgers": ledgers, "backup_folders": folders,
	})
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(configHome, "fid")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "accepted-build.json"), record, 0o600); err != nil {
		t.Fatal(err)
	}
}

func testBuildRefusalMessage(t *testing.T) string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("fid build unstamped (sha256:%x) is refused. Use accepted build %s (%s) or previous build %s (%s)",
		sha256.Sum256(data), protectedRevision, protectedDigest, previousRevision, previousDigest)
}

func TestUnacceptedBuildRefusesProtectedLedger(t *testing.T) { //nolint:paralleltest // The project commands read the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	workspace := clonePristineWorkspace(t)
	linked := gittest.AddWorktree(t, workspace)
	ledger := config.LedgerDir(workspace)
	id, err := config.ReadProjectIdentity(workspace)
	if err != nil {
		t.Fatal(err)
	}
	protectTestLedgers(t, configHome, []string{ledger}, []string{id})

	before := grammarTree(t, ledger)
	for _, row := range []struct {
		name, root string
		args       []string
	}{
		{"read", workspace, []string{"status"}},
		{"write", linked, []string{"issue", "create", "--kind", "task", "--title", "Must not be written", "--actor", "human:mark", "--idempotency-key", "protected"}},
		{"rebuild", linked, []string{"rebuild"}},
		{"backup", workspace, []string{"backup"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			result := grammarExecute(row.root, append([]string{"--json"}, row.args...)...)
			if result.err == nil || result.stdout != "" || !strings.Contains(result.stderr, protectedRevision) || !strings.Contains(result.stderr, "unstamped") {
				t.Fatalf("expected refusal naming installed and unstamped builds; got %#v", result)
			}
			if after := grammarTree(t, ledger); !reflect.DeepEqual(before, after) {
				t.Fatal("refused command changed a protected ledger")
			}
		})
	}
}

func TestUnacceptedBuildRefusesProtectedBackupFolderFromCopy(t *testing.T) {
	t.Parallel()
	fixture := newBackupFixture(t)
	workspace, id := fixture.project()
	fixture.setTarget(fixture.target)
	decodeBackupSuccess(t, fixture.backup(workspace, "--json"))

	copied := t.TempDir()
	if err := copyWorkspaceTree(workspace, copied); err != nil {
		t.Fatal(err)
	}
	if err := gittest.CheckRepository(copied); err != nil {
		t.Fatal(err)
	}
	if result := grammarExecute(copied, "--json", "issue", "create", "--kind", "task", "--title", "Only on the copy",
		"--actor", "human:mark", "--idempotency-key", "copied-record"); result.err != nil {
		t.Fatalf("write to unprotected copy: %#v", result)
	}
	protectTestLedgers(t, fixture.configHome, []string{config.LedgerDir(workspace)}, []string{id})
	before := grammarTree(t, config.LedgerDir(copied))
	cache := grammarTree(t, fixture.cacheHome)
	commit := fixture.targetMain()
	result := fixture.backup(copied, "--json")
	if result.err == nil || result.stdout != "" || !strings.Contains(result.stderr, protectedRevision) ||
		!strings.Contains(result.stderr, id) || !strings.Contains(result.stderr, "protected backup folder") {
		t.Errorf("expected refusal naming builds and backup folder, got %#v", result)
	}
	if fixture.targetMain() != commit || !reflect.DeepEqual(before, grammarTree(t, config.LedgerDir(copied))) ||
		!reflect.DeepEqual(cache, grammarTree(t, fixture.cacheHome)) {
		t.Fatal("refused backup changed the copy, cache or remote tip")
	}
}

func TestUnacceptedBuildRefusesRestoreIntoProtectedEmptyLedger(t *testing.T) {
	t.Parallel()
	fixture := newBackupFixture(t)
	workspace, id := fixture.project()
	fixture.setTarget(fixture.target)
	decodeBackupSuccess(t, fixture.backup(workspace, "--json"))

	target := gittest.NewWorkspace(t)
	if err := config.EnsureProjectIdentity(target, id); err != nil {
		t.Fatal(err)
	}
	protectTestLedgers(t, fixture.configHome, []string{config.LedgerDir(target)}, []string{id})
	before := grammarTree(t, target)
	result := fixture.restore(target, "--json")
	if result.err == nil || result.stdout != "" || !strings.Contains(result.stderr, protectedRevision) {
		t.Errorf("expected restore refusal naming accepted build, got %#v", result)
	}
	if !reflect.DeepEqual(before, grammarTree(t, target)) {
		t.Fatal("refused restore changed the empty repository")
	}
}

func TestUnstampedBuildCannotAcceptItself(t *testing.T) { //nolint:paralleltest // Accepting a build uses the user's XDG directory.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	root := clonePristineWorkspace(t)
	result := grammarExecute(root, "--json", "maintenance", "accept-build", "--protect", root)
	if result.err == nil || result.stdout != "" || !strings.Contains(result.stderr, "unstamped") {
		t.Fatalf("expected refusal to accept an unstamped build, got %#v", result)
	}
	if _, err := os.Stat(filepath.Join(configHome, "fid", "accepted-build.json")); !os.IsNotExist(err) {
		t.Fatalf("unstamped build installed acceptance: %v", err)
	}
}

func TestUnacceptedBuildRefusesAllProjectCommands(t *testing.T) { //nolint:paralleltest // Protect this isolated project via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	workspace := clonePristineWorkspace(t)
	ledger := config.LedgerDir(workspace)
	id, err := config.ReadProjectIdentity(workspace)
	if err != nil {
		t.Fatal(err)
	}
	protectTestLedgers(t, configHome, []string{ledger}, []string{id})
	assertEveryProjectCommandRefuses(t, workspace, repositoryRefusal{
		message: testBuildRefusalMessage(t),
		reason:  "unaccepted-build",
		names:   []string{ledger},
	}, workspace)
}

func TestUnacceptedBuildRefusesBeforeOpeningProjection(t *testing.T) { //nolint:paralleltest // Protect this isolated project via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	workspace := clonePristineWorkspace(t)
	ledger := config.LedgerDir(workspace)
	id, err := config.ReadProjectIdentity(workspace)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ledger, config.DatabaseFileName), []byte("unreadable as SQLite"), 0o600); err != nil {
		t.Fatal(err)
	}
	protectTestLedgers(t, configHome, []string{ledger}, []string{id})
	before := grammarTree(t, ledger)
	result := grammarExecute(workspace, "--json", "status")
	if result.err == nil || !strings.Contains(result.stderr, protectedRevision) || !strings.Contains(result.stderr, "unaccepted-build") {
		t.Fatalf("expected build refusal before SQLite could be opened, got %#v", result)
	}
	if !reflect.DeepEqual(before, grammarTree(t, ledger)) {
		t.Fatal("refusal changed the protected ledger")
	}
}

func TestUnacceptedBackupRefusesProtectedLedgerBeforeIdentity(t *testing.T) {
	t.Parallel()
	fixture := newBackupFixture(t)
	workspace, id := fixture.project()
	ledger := config.LedgerDir(workspace)
	fixture.setTarget(fixture.target)
	protectTestLedgers(t, fixture.configHome, []string{ledger}, []string{id})
	if err := os.Remove(filepath.Join(workspace, config.ProjectIdentityFileName)); err != nil {
		t.Fatal(err)
	}
	before := grammarTree(t, ledger)
	// The backup's environment is independent of project discovery's
	// process environment. It must refuse even before reading identity.
	result := fixture.backup(workspace, "--json")
	if result.err == nil || result.stdout != "" || !strings.Contains(result.stderr, protectedRevision) ||
		!strings.Contains(result.stderr, "protected ledger") {
		t.Fatalf("expected build refusal before reading project identity, got %#v", result)
	}
	if !reflect.DeepEqual(before, grammarTree(t, ledger)) {
		t.Fatal("refused backup recorded an attempt on the protected ledger")
	}
}

func TestUnacceptedExportRefusesProtectedProjectBeforeArchivePath(t *testing.T) { //nolint:paralleltest // Protect this isolated project via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	workspace := clonePristineWorkspace(t)
	ledger := config.LedgerDir(workspace)
	id, err := config.ReadProjectIdentity(workspace)
	if err != nil {
		t.Fatal(err)
	}
	protectTestLedgers(t, configHome, []string{ledger}, []string{id})
	archive := filepath.Join(t.TempDir(), "missing", "recovery.zip")
	before := grammarTree(t, ledger)
	want := repositoryRefusal{
		message: testBuildRefusalMessage(t),
		reason:  "unaccepted-build",
		names:   []string{ledger},
	}
	for _, args := range [][]string{
		{"export", "create", archive},
		{"export", "import", archive, "--repository", workspace, "--idempotency-key", "missing-parent"},
	} {
		t.Run(args[1], func(t *testing.T) {
			result := grammarExecute(workspace, append([]string{"--json"}, args...)...)
			if cli.ExitCode(result.err) != 4 || result.stdout != "" {
				t.Errorf("expected exit 4 without stdout, got %#v", result)
			}
			assertRepositoryRefusal(t, "export."+args[1], want, result.stderr)
			if !reflect.DeepEqual(before, grammarTree(t, ledger)) {
				t.Fatal("refused export changed the protected ledger")
			}
		})
	}
}

func TestUnacceptedExportRefusesProtectedOutputPath(t *testing.T) { //nolint:paralleltest // Protect this isolated project via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	protected := clonePristineWorkspace(t)
	copied := clonePristineWorkspace(t)
	ledger := config.LedgerDir(protected)
	id, err := config.ReadProjectIdentity(protected)
	if err != nil {
		t.Fatal(err)
	}
	protectTestLedgers(t, configHome, []string{ledger}, []string{id})
	before := grammarTree(t, ledger)
	// An archive destination is a writable path supplied separately from
	// the project. It must not allow a copy to overwrite protected data.
	result := grammarExecute(copied, "--json", "export", "create", filepath.Join(ledger, config.DatabaseFileName))
	if result.err == nil || result.stdout != "" || !strings.Contains(result.stderr, protectedRevision) ||
		!strings.Contains(result.stderr, "unaccepted-build") {
		t.Errorf("expected protected output refusal, got %#v", result)
	}
	if !reflect.DeepEqual(before, grammarTree(t, ledger)) {
		t.Fatal("refused export changed protected ledger files")
	}
}

func TestUnacceptedExportRefusesProtectedArchiveInput(t *testing.T) { //nolint:paralleltest // Protect this isolated project via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	workspace := clonePristineWorkspace(t)
	ledger := config.LedgerDir(workspace)
	id, err := config.ReadProjectIdentity(workspace)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(ledger, "recovery.zip")
	if result := grammarExecute(workspace, "--json", "export", "create", archive); result.err != nil {
		t.Fatalf("prepare a valid archive: %#v", result)
	}
	protectTestLedgers(t, configHome, []string{ledger}, []string{id})
	target := gittest.NewWorkspace(t)
	before := grammarTree(t, target)
	for _, args := range [][]string{
		{"--json", "export", "validate", archive},
		{"--json", "export", "import", archive, "--repository", target, "--idempotency-key", "protected-import"},
	} {
		result := grammarExecute(target, args...)
		if result.err == nil || result.stdout != "" || !strings.Contains(result.stderr, protectedRevision) ||
			!strings.Contains(result.stderr, "unaccepted-build") {
			t.Errorf("expected protected input refusal for %v, got %#v", args, result)
		}
	}
	if !reflect.DeepEqual(before, grammarTree(t, target)) {
		t.Fatal("refused import changed the empty target")
	}
}
