package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
)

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
