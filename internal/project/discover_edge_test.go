package project

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestDiscoverRefusesWorktreesInsideTheLedger(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, path string
		unsafe     bool
	}{
		{name: "at the ledger", path: "fid", unsafe: true},
		{name: "below the ledger", path: "fid/linked", unsafe: true},
		{name: "beside the ledger", path: "fid-linked"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			repository := newDiscoveryRepository(t)
			discoveryCommit(t, repository)
			common := discoveryGitCommonDir(t, repository)
			linked := filepath.Join(common, filepath.FromSlash(test.path))
			discoveryGit(t, repository, "worktree", "add", "-q", "--detach", linked)
			for _, root := range []string{repository, linked} {
				got, err := Discover(root)
				if test.unsafe && root == linked {
					assertUnsafeLedger(t, err, config.LedgerDir(repository), linked)
				} else if err != nil || got != root {
					t.Fatalf("Discover(%q) = %q, %v; want %q", root, got, err, root)
				}
			}
		})
	}
}

func TestDiscoverAnchorsRelativeGitDirBeforeChangingDirectory(t *testing.T) { //nolint:paralleltest // Changes the working directory and GIT_DIR like a git hook.
	for _, linked := range []bool{false, true} {
		name := "main worktree"
		if linked {
			name = "linked worktree"
		}
		t.Run(name, func(t *testing.T) {
			repository := newDiscoveryRepository(t)
			root := repository
			if linked {
				discoveryCommit(t, repository)
				root = filepath.Join(t.TempDir(), "linked")
				discoveryGit(t, repository, "worktree", "add", "-q", "--detach", root)
			}
			gitDir := discoveryGitText(t, root, "rev-parse", "--absolute-git-dir")
			relative, err := filepath.Rel(root, gitDir)
			if err != nil {
				t.Fatal(err)
			}
			nested := filepath.Join(root, "nested")
			if err := os.Mkdir(nested, 0o755); err != nil {
				t.Fatal(err)
			}
			t.Chdir(root)
			t.Setenv("GIT_DIR", relative)
			if got, err := Discover(nested); err != nil || got != gittest.ResolvedPath(t, root) {
				t.Fatalf("Discover(%q) with GIT_DIR=%q = %q, %v; want %q", nested, relative, got, err, root)
			}
			if got := os.Getenv("GIT_DIR"); got != relative {
				t.Fatalf("Discover changed GIT_DIR to %q", got)
			}
		})
	}
}

func TestDiscoverOldGitRefusalNamesItsVersion(t *testing.T) { //nolint:paralleltest // Replaces PATH with an old-git simulation.
	repository := newDiscoveryRepository(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	// Git before 2.31 echoes the unknown rev-parse option, then prints the
	// common directory and exits successfully. Delegate all other behavior.
	script := "#!/bin/sh\n" +
		"for arg do if [ \"$arg\" = --version ]; then echo 'git version 2.30.9'; exit 0; fi; done\n" +
		"for arg do [ \"$arg\" != --path-format=absolute ] || printf '%s\\n' --path-format=absolute; done\n" +
		"exec '" + strings.ReplaceAll(git, "'", "'\\''") + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	_, err = Discover(repository)
	assertUnsafeLedger(t, err)
	var unavailable *RepositoryUnavailableError
	if !errors.As(err, &unavailable) {
		t.Fatal(err)
	}
	for _, text := range []string{"git version 2.30.9", "2.31"} {
		if !strings.Contains(unavailable.Detail, text) {
			t.Errorf("refusal detail %q does not name %q", unavailable.Detail, text)
		}
	}
}

func TestDiscoverRelativeGitDirNamingAnotherLedgerIsRefused(t *testing.T) { //nolint:paralleltest // Changes cwd and GIT_DIR.
	repository := newDiscoveryRepository(t)
	other := newDiscoveryRepository(t)
	otherCommon := filepath.Join(other, ".git")
	relative, err := filepath.Rel(repository, otherCommon)
	if err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(repository, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repository)
	t.Setenv("GIT_DIR", relative)
	_, err = Discover(nested)
	assertUnsafeLedger(t, err, config.LedgerDir(repository), filepath.Join(otherCommon, config.LedgerDirName))
}
