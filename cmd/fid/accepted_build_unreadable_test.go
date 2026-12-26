package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
)

func TestUnreadableAcceptanceRefusesLedgerAndBackup(t *testing.T) { //nolint:paralleltest // Use the backup fixture's XDG config for project discovery too.
	fixture := newBackupFixture(t)
	t.Setenv("XDG_CONFIG_HOME", fixture.configHome)
	workspace, id := fixture.project()
	fixture.setTarget(fixture.target)
	decodeBackupSuccess(t, fixture.backup(workspace, "--json"))
	ledger := config.LedgerDir(workspace)
	protectTestLedgers(t, fixture.configHome, []string{ledger}, []string{id})
	path := filepath.Join(fixture.configHome, "fid", "accepted-build.json")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(path, 0o600); err != nil {
			t.Error(err)
		}
	})
	if _, err := os.ReadFile(path); !os.IsPermission(err) {
		if err == nil {
			t.Skip("runner can read files with no permissions")
		}
		t.Fatal(err)
	}
	before, cache := grammarTree(t, ledger), grammarTree(t, fixture.cacheHome)
	commit := fixture.targetMain()
	want := repositoryRefusal{
		message: "cannot check accepted fid builds",
		reason:  "accepted-build-unavailable",
		names:   []string{path, "permission denied"},
	}
	for _, row := range []struct {
		operation string
		run       func() commandExecutionResult
	}{
		{"project.status", func() commandExecutionResult { return grammarExecute(workspace, "--json", "status") }},
		{"issue.create", func() commandExecutionResult {
			return grammarExecute(workspace, "--json", "issue", "create", "--kind", "task", "--title", "Must not be written",
				"--actor", "human:mark", "--idempotency-key", "unreadable-acceptance")
		}},
		{"project.backup", func() commandExecutionResult { return fixture.backup(workspace, "--json") }},
	} {
		t.Run(row.operation, func(t *testing.T) {
			result := row.run()
			if cli.ExitCode(result.err) != 4 || result.stdout != "" {
				t.Errorf("expected exit 4 with no stdout, got %#v", result)
			}
			assertRepositoryRefusal(t, row.operation, want, result.stderr)
			if !reflect.DeepEqual(before, grammarTree(t, ledger)) || !reflect.DeepEqual(cache, grammarTree(t, fixture.cacheHome)) || fixture.targetMain() != commit {
				t.Fatal("refused command changed the ledger, backup cache or remote tip")
			}
		})
	}
}

func TestUnacceptedExportRefusesUncertainParentWhenLedgerUnreadable(t *testing.T) { //nolint:paralleltest // Protect this isolated project via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	protected, independent := clonePristineWorkspace(t), clonePristineWorkspace(t)
	ledger := config.LedgerDir(protected)
	id, err := config.ReadProjectIdentity(protected)
	if err != nil {
		t.Fatal(err)
	}
	protectTestLedgers(t, configHome, []string{ledger}, []string{id})
	// A new protected link that cannot be inspected makes a candidate
	// archive parent alias uncertain, even though its target is writable.
	external := t.TempDir()
	archive := filepath.Join(external, "archive.zip")
	if err := os.WriteFile(archive, []byte("protected member"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(ledger, "new-link")); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "recent")
	if err := os.Symlink(external, alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ledger, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(ledger, 0o700); err != nil {
			t.Error(err)
		}
	})
	if _, err := os.ReadDir(ledger); !os.IsPermission(err) {
		if err == nil {
			t.Skip("runner can read directories with no permissions")
		}
		t.Fatal(err)
	}
	result := grammarExecute(independent, "--json", "export", "create", filepath.Join(alias, "archive.zip"))
	if result.err == nil || result.stdout != "" || !strings.Contains(result.stderr, "accepted-build-unavailable") {
		t.Errorf("expected refusal for uncertain archive parent, got %#v", result)
	}
	if data, err := os.ReadFile(archive); err != nil || string(data) != "protected member" {
		t.Errorf("refused export changed protected member (%d bytes): %v", len(data), err)
	}
	if result := grammarExecute(independent, "--json", "export", "create", filepath.Join(t.TempDir(), "independent.zip")); result.err != nil {
		t.Errorf("independent export refused: %#v", result)
	}
}
