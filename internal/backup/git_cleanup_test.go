package backup

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitNetworkReportsCleanupFailure(t *testing.T) {
	t.Parallel()
	repository, tree := memberFolder(t, "project", map[string][]byte{"data": []byte("fixture")})
	commit, err := repository.output(strings.NewReader("fixture\n"), "commit-tree", tree)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.run(nil, "update-ref", remoteRef, commit); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target.git")
	environment := append(repository.environment, "GIT_ALLOW_PROTOCOL=file")
	if _, err := runGit(repository.workingDir, environment, nil, "init", "--bare", "-q", "--template=", target); err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(target, "hooks")
	if err := os.Mkdir(hooks, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, "pre-receive"), []byte("#!/bin/sh\necho denied by test >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	cleanupCause := errors.New("cannot verify transport cleanup")
	runner := gitWithTimeout(networkTimeout)
	runner.waitForGroup = func(group int) error {
		// Actually finish cleanup, then simulate a failed observation. The
		// command, its exit status and both output streams come from real git.
		if err := waitForGitGroup(group); err != nil {
			return err
		}
		return cleanupCause
	}
	for _, test := range []struct {
		name      string
		arguments []string
		gitReason string
		rejection string
	}{
		{"successful exit", []string{"ls-remote", repository.gitDir, remoteRef}, "", ""},
		{"unreachable target", []string{"ls-remote", filepath.Join(t.TempDir(), "missing.git"), remoteRef}, "does not appear to be a git repository", ""},
		{"rejected push", []string{"push", "--porcelain", target, commit + ":" + remoteRef}, "denied by test", "pre-receive hook declined"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			arguments := append([]string{"--git-dir=" + repository.gitDir}, test.arguments...)
			stdout, err := runner.run(repository.workingDir, environment, nil, arguments...)
			if !errors.Is(err, cleanupCause) || !strings.Contains(err.Error(), "clean up git process group") {
				t.Fatalf("git error = %v, want the cleanup failure", err)
			}
			var exitError *exec.ExitError
			if test.gitReason == "" {
				if errors.As(err, &exitError) || stdout != commit+"\t"+remoteRef+"\n" {
					t.Fatalf("git = %q, %v, want successful command with failed cleanup", stdout, err)
				}
			} else if !errors.As(err, &exitError) || !strings.Contains(err.Error(), test.gitReason) {
				t.Errorf("git error = %v, want exit failure with %q alongside cleanup failure", err, test.gitReason)
			}
			detail := rejectedPush(err)
			if test.rejection == "" {
				if detail != "" {
					t.Errorf("rejected push detail = %q, want no rejection", detail)
				}
			} else if !strings.Contains(detail, test.rejection) || !strings.Contains(detail, test.gitReason) || !strings.Contains(detail, cleanupCause.Error()) {
				t.Errorf("rejected push detail = %q, want rejection, remote reason and cleanup failure", detail)
			}
		})
	}
}
