package project

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

//nolint:paralleltest // Simulates unsupported batch output through PATH.
func TestBatchedRepositoryReadsMatchSeparateReads(t *testing.T) {
	for _, state := range []string{
		"clean", "staged", "unstaged", "untracked", "unmerged", "detached", "linked",
		"operation", "linked operation", "newline filename", "newline directory", "tracked-ignored", "tracked-flags", "unborn",
	} {
		t.Run(state, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			root := batchedReadFixture(t, state)
			batched := readRepositoryEvidence(root)
			if state == "linked operation" && (batched.fullErr != "<nil>" || batched.full.Operation != "merge") {
				t.Errorf("ObserveRepository operation = %q, error = %s, want merge without error", batched.full.Operation, batched.fullErr)
			}
			originalState, originalErr := localStateBeforeBatching(root)
			installSeparateReadsGit(t)
			separate := readRepositoryEvidence(root)
			if !reflect.DeepEqual(batched, separate) {
				t.Fatalf("batched reads: %#v\nseparate reads: %#v", batched, separate)
			}
			if state != "unborn" && (separate.discoveryErr != "<nil>" || separate.localState == "" || separate.localErr != "<nil>") {
				t.Fatalf("fixture did not yield a discovery and local-state digest: %#v", separate)
			}
			if batched.localState != originalState || batched.localErr != fmt.Sprint(originalErr) {
				t.Errorf("LocalState = (%q, %s), before batching = (%q, %v)", batched.localState, batched.localErr, originalState, originalErr)
			}
		})
	}
}

type repositoryEvidence struct {
	root, discoveryErr   string
	full, head           Observation
	fullErr, headErr     string
	localState, localErr string
}

func readRepositoryEvidence(root string) repositoryEvidence {
	discovered, discoveryErr := Discover(root)
	full, fullErr := ObserveRepository(root)
	head, headErr := ObserveHead(root)
	state, localErr := LocalState(root)
	return repositoryEvidence{discovered, fmt.Sprint(discoveryErr), full, head, fmt.Sprint(fullErr), fmt.Sprint(headErr), state, fmt.Sprint(localErr)}
}

func batchedReadFixture(t *testing.T, state string) string {
	t.Helper()
	root := initRepositoryFixture(t)
	switch state {
	case "staged":
		writeFixtureFile(t, root, "tracked.txt", "staged\n")
		runGit(t, root, "add", "tracked.txt")
		writeFixtureFile(t, root, "tracked.txt", "base\n")
	case "unstaged":
		writeFixtureFile(t, root, "tracked.txt", "edited\n")
	case "untracked":
		writeFixtureFile(t, root, "scratch.txt", "new\n")
	case "unmerged":
		blob := discoveryGitText(t, root, "rev-parse", "HEAD:tracked.txt")
		cmd := exec.Command("git", "-C", root, "update-index", "--index-info")
		cmd.Stdin = strings.NewReader("0 " + strings.Repeat("0", len(blob)) + "\ttracked.txt\n100644 " + blob + " 1\ttracked.txt\n100644 " + blob + " 2\ttracked.txt\n")
		requireRepositorySuccess(t, cmd.Run())
	case "detached":
		runGit(t, root, "checkout", "-q", "--detach", "HEAD")
	case "linked", "linked operation":
		linked := filepath.Join(t.TempDir(), "linked")
		runGit(t, root, "worktree", "add", "-q", "--detach", linked)
		root = linked
		if state == "linked operation" {
			gitDir := discoveryGitText(t, root, "rev-parse", "--absolute-git-dir")
			writeFixtureFile(t, gitDir, "MERGE_HEAD", replacementOID(t, root)+"\n")
		}
	case "operation":
		writeFixtureFile(t, root, ".git/MERGE_HEAD", replacementOID(t, root)+"\n")
	case "newline filename":
		name := "new\n\t? file.txt"
		writeFixtureFile(t, root, name, "staged\n")
		runGit(t, root, "add", name)
		writeFixtureFile(t, root, name, "edited\n")
		writeFixtureFile(t, root, "? other\n\tfile", "untracked\n")
	case "newline directory":
		root = newlineDirectory(t, "worktree\n")
		discoveryGit(t, root, "init", "-q", "--template=")
		discoveryCommit(t, root)
	case "tracked-ignored":
		writeFixtureFile(t, root, ".git/info/exclude", "tracked.txt\nignored.txt\n")
		writeFixtureFile(t, root, "ignored.txt", "ignored\n")
	case "tracked-flags":
		runGit(t, root, "update-index", "--assume-unchanged", "tracked.txt")
		writeFixtureFile(t, root, "tracked.txt", "hidden\n")
	case "unborn":
		runGit(t, root, "symbolic-ref", "HEAD", "refs/heads/missing")
	}
	return root
}

func installSeparateReadsGit(t *testing.T) {
	t.Helper()
	git, err := exec.LookPath("git")
	requireRepositorySuccess(t, err)
	bin := t.TempDir()
	// Simulate batch options that fail or return output we can't safely frame.
	// The fallback invokes real Git with the original separate arguments.
	script := `#!/bin/sh
case "$*" in
*'rev-parse --show-toplevel --path-format=absolute --git-common-dir'*) exit 129;;
*'rev-parse --show-toplevel --git-dir HEAD HEAD^{tree}'*) printf 'ambiguous\npath\n'; exit 0;;
*'rev-parse --git-dir HEAD'*) exit 129;;
*'ls-files --stage -v -z --cached --others --exclude-standard'*) printf 'H unsupported\ttracked.txt\000'; exit 0;;
esac
exec '` + strings.ReplaceAll(git, "'", "'\\''") + `' "$@"
`
	requireRepositorySuccess(t, os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}
