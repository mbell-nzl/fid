package gittest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// BlockGH prevents tests and their fid children from reaching a real gh.
// The same directory links to the existing git so each lookup stops there.
// Individual tests can put their own gh or git earlier on PATH.
func BlockGH() (func(), error) {
	git, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("find git on PATH: %w", err)
	}
	git, err = filepath.Abs(git)
	if err != nil {
		return nil, fmt.Errorf("resolve absolute git path: %w", err)
	}
	dir, err := os.MkdirTemp("", "fid-test-gh-")
	if err != nil {
		return nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		cleanup()
		return nil, err
	}
	if err := os.Symlink(git, filepath.Join(dir, "git")); err != nil {
		cleanup()
		return nil, fmt.Errorf("link git in the test PATH: %w", err)
	}
	if err := os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		cleanup()
		return nil, err
	}
	return cleanup, nil
}
