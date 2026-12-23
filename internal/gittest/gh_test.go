package gittest_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestBlockGHPutsExistingGitFirst(t *testing.T) { //nolint:paralleltest // BlockGH changes the process PATH.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	workspace := gittest.NewWorkspace(t)
	originalGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	// Put a stand-in for the host gh on PATH so a broken guard never runs it.
	hostBin := t.TempDir()
	if err := os.WriteFile(filepath.Join(hostBin, "gh"), []byte("#!/bin/sh\necho unblocked gh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", hostBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cleanup, err := gittest.BlockGH()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)

	git, err := exec.LookPath("git")
	if want := filepath.Join(filepath.SplitList(os.Getenv("PATH"))[0], "git"); err != nil || git != want {
		t.Fatalf("git lookup = %q, %v; want the first PATH directory's %q", git, err, want)
	}
	if got, want := gittest.ResolvedPath(t, git), gittest.ResolvedPath(t, originalGit); got != want {
		t.Fatalf("git resolves to %q, want the original %q", got, want)
	}
	for _, args := range [][]string{{"--version"}, {"--exec-path"}, {"-C", workspace, "rev-parse", "--show-toplevel"}} {
		want, err := exec.CommandContext(t.Context(), originalGit, args...).Output()
		if err != nil {
			t.Fatalf("original git %v: %v", args, err)
		}
		if got, err := exec.CommandContext(t.Context(), "git", args...).Output(); err != nil || string(got) != string(want) {
			t.Errorf("git %v = %q, %v; want %q", args, got, err, want)
		}
	}
	cmd := exec.CommandContext(t.Context(), "gh", "--version")
	cmd.Dir = workspace
	var exit *exec.ExitError
	if output, err := cmd.CombinedOutput(); !errors.As(err, &exit) || exit.ExitCode() != 1 || len(output) != 0 {
		t.Errorf("blocked gh = %q, %v; want silent exit 1", output, err)
	}
}
