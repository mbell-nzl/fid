//go:build linux

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"golang.org/x/sys/unix"
)

// Observe actual file opens, so a check that runs after reading the input
// cannot pass merely by returning the same refusal.
func TestUnacceptedBuildRefusesBeforeOpeningExplicitInput(t *testing.T) { //nolint:paralleltest // Protect this isolated project via the process's XDG config.
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	workspace := clonePristineWorkspace(t)
	copied := clonePristineWorkspace(t)
	ledger := config.LedgerDir(workspace)
	id, err := config.ReadProjectIdentity(workspace)
	if err != nil {
		t.Fatal(err)
	}
	protectTestLedgers(t, configHome, []string{ledger}, []string{id})
	input := filepath.Join(ledger, config.ConfigFileName)
	hardlink := filepath.Join(t.TempDir(), "hardlink")
	if err := os.Link(input, hardlink); err != nil {
		t.Fatal(err)
	}
	watch, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(watch) })
	if _, err := unix.InotifyAddWatch(watch, input, unix.IN_OPEN); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{input, hardlink} {
		for _, args := range protectedInputCommands(path) {
			result := grammarExecute(copied, append([]string{"--json"}, args...)...)
			if result.err == nil || cli.ExitCode(result.err) != 4 {
				t.Fatalf("expected build refusal for %v, got %#v", args, result)
			}
			buffer := make([]byte, 4096)
			if n, err := unix.Read(watch, buffer); !errors.Is(err, unix.EAGAIN) {
				t.Fatalf("%v opened the protected input: %d event bytes, %v", args, n, err)
			}
		}
	}
}
