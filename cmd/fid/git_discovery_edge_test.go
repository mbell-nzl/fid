package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestEveryProjectCommandRefusesAWorktreeAtTheLedger(t *testing.T) {
	t.Parallel()
	repository := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	unsafeLedgerGit(t, repository, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false",
		"commit", "-q", "--no-verify", "--allow-empty", "-m", "base")
	linked := config.LedgerDir(repository)
	unsafeLedgerGit(t, repository, "worktree", "add", "-q", "--detach", linked)
	assertEveryProjectCommandRefuses(t, linked, repositoryRefusal{
		message: unsafeLedgerMessage, reason: "unsafe-path", names: []string{linked},
	}, repository)
}

func TestOldGitRefusalShowsInstalledAndRequiredVersions(t *testing.T) { //nolint:paralleltest // Replaces PATH with an old-git simulation.
	root := clonePristineWorkspace(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\n" +
		"for arg do if [ \"$arg\" = --version ]; then echo 'git version 2.30.9.vendor'; exit 0; fi; done\n" +
		"for arg do [ \"$arg\" != --path-format=absolute ] || printf '%s\\n' --path-format=absolute; done\n" +
		"exec '" + strings.ReplaceAll(git, "'", "'\\''") + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	before := snapshotWorkspace(t, root)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, jsonMode := range []bool{false, true} {
		args := []string{"issue", "list"}
		if jsonMode {
			args = append([]string{"--json"}, args...)
		}
		result := grammarExecute(root, args...)
		if cli.ExitCode(result.err) != 4 || result.stdout != "" {
			t.Fatalf("old git (json %t) = %#v; want refusal with exit 4", jsonMode, result)
		}
		prose := strings.Join(strings.Fields(result.stderr), " ")
		for _, text := range []string{"git version 2.30.9.vendor", "git 2.31 or later"} {
			if !strings.Contains(prose, text) {
				t.Errorf("old git refusal %q does not name %q", result.stderr, text)
			}
		}
		if jsonMode {
			assertRepositoryRefusal(t, "issue.list", repositoryRefusal{message: unsafeLedgerMessage, reason: "unsafe-path"}, result.stderr)
		}
	}
	if after := snapshotWorkspace(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("old git refusal changed the repository")
	}
}

func TestHookWithRelativeGitDirAndProjectSubdirectory(t *testing.T) {
	t.Parallel()
	binary := buildAdoptedFID(t)
	for _, linked := range []bool{false, true} {
		name := "main worktree"
		if linked {
			name = "linked worktree"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := gittest.ResolvedPath(t, clonePristineWorkspace(t))
			if linked {
				root = gittest.ResolvedPath(t, gittest.AddWorktree(t, root))
			}
			nested := filepath.Join(root, "nested")
			if err := os.Mkdir(nested, 0o755); err != nil {
				t.Fatal(err)
			}
			gitDir := strings.TrimSuffix(unsafeLedgerGit(t, root, "rev-parse", "--absolute-git-dir"), "\n")
			relative, err := filepath.Rel(root, gitDir)
			if err != nil {
				t.Fatal(err)
			}
			// A real child has the hook's cwd and environment, independently
			// of the command suite's injected working-directory context.
			for _, args := range [][]string{
				{"--project", "nested", "--json", "issue", "create", "--kind", "task", "--title", "From a hook", "--actor", "human:hook", "--idempotency-key", "hook"},
				{"--project", "nested", "--json", "issue", "list"},
			} {
				cmd := exec.CommandContext(t.Context(), binary, args...)
				cmd.Dir = root
				cmd.Env = append(os.Environ(), "GIT_DIR="+relative, "XDG_CONFIG_HOME="+t.TempDir())
				output, err := cmd.CombinedOutput()
				if err != nil || !strings.Contains(string(output), "From a hook") {
					t.Fatalf("fid %v with GIT_DIR=%q: %v\n%s", args, relative, err, output)
				}
			}
			if entries, err := os.ReadDir(nested); err != nil || len(entries) != 0 {
				t.Fatalf("project subdirectory contains %v, %v; want no ledger files", entries, err)
			}
		})
	}
}
