package backup

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGitNetworkCommandsTimeOutAndStopTheirHelpers(t *testing.T) {
	t.Parallel()
	for _, verb := range []string{"ls-remote", "fetch", "push"} {
		t.Run(verb, func(t *testing.T) {
			t.Parallel()
			repository, tree := memberFolder(t, "project", map[string][]byte{"data": []byte("fixture")})
			commit, err := repository.output(strings.NewReader("fixture\n"), "commit-tree", tree)
			if err != nil {
				t.Fatal(err)
			}
			bin := t.TempDir()
			marker := filepath.Join(bin, "helper-finished")
			// The descendant retains git's output pipes and would finish after
			// the deadline if only the top-level git process were killed.
			helper := "#!/bin/sh\necho started > \"$FID_TIMEOUT_MARKER.started\"\n(sleep 3; echo survived > \"$FID_TIMEOUT_MARKER\") &\nwait\n"
			if err := os.WriteFile(filepath.Join(bin, "git-remote-fidtimeout"), []byte(helper), 0o700); err != nil {
				t.Fatal(err)
			}
			environment := append(repository.environment, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"FID_TIMEOUT_MARKER="+marker, "GIT_ALLOW_PROTOCOL=fidtimeout")
			args := []string{"--git-dir=" + repository.gitDir, verb, "fidtimeout::offline"}
			if verb == "push" {
				args = append(args, commit+":refs/heads/main")
			}
			started := time.Now()
			err = streamGitWithTimeout(repository.workingDir, environment, nil, io.Discard, time.Second, args...)
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "timed out") {
				t.Fatalf("%s = %v, want a deadline error naming the timeout", verb, err)
			}
			if elapsed := time.Since(started); elapsed > 3*time.Second {
				t.Fatalf("%s took %s, want its inherited pipes bounded too", verb, elapsed)
			}
			if _, err := os.Stat(marker + ".started"); err != nil {
				t.Fatalf("%s never started its transport helper: %v", verb, err)
			}
			time.Sleep(3100 * time.Millisecond)
			if _, err := os.Lstat(marker); !os.IsNotExist(err) {
				t.Fatalf("%s left its transport helper running after timeout: %v", verb, err)
			}
			// A subsequent git command still works in the same private clone.
			if _, err := repository.text("rev-parse", commit+"^{tree}"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGitLocalCommandsDoNotUseTheNetworkDeadline(t *testing.T) {
	t.Parallel()
	repository, tree := memberFolder(t, "project", map[string][]byte{"data": []byte("fixture")})
	var output strings.Builder
	err := streamGitWithTimeout(repository.workingDir, repository.environment, nil, &output, -time.Second,
		"--git-dir="+repository.gitDir, "cat-file", "-t", tree)
	if err != nil || output.String() != "tree\n" {
		t.Fatalf("local cat-file = %q, %v; want success despite expired network deadline", output.String(), err)
	}
}

func TestGitNetworkExitStopsHelpersHoldingOutputPipes(t *testing.T) {
	t.Parallel()
	repository, _ := memberFolder(t, "project", map[string][]byte{"data": []byte("fixture")})
	bin := t.TempDir()
	marker := filepath.Join(bin, "helper-finished")
	// The helper exits immediately with a child still holding git's stderr.
	// The pipe wait must be bounded, and that child must be stopped too.
	helper := "#!/bin/sh\n(sleep 1; echo survived > \"$FID_TIMEOUT_MARKER\") &\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "git-remote-fidtimeout"), []byte(helper), 0o700); err != nil {
		t.Fatal(err)
	}
	environment := append(repository.environment, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FID_TIMEOUT_MARKER="+marker, "GIT_ALLOW_PROTOCOL=fidtimeout")
	err := streamGitWithTimeout(repository.workingDir, environment, nil, io.Discard, 500*time.Millisecond,
		"--git-dir="+repository.gitDir, "ls-remote", "fidtimeout::offline")
	if err == nil {
		t.Fatal("broken transport succeeded")
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatalf("git left its transport descendant running after the pipe wait: %v", err)
	}
}

func TestGitCompletedNetworkProtocolStopsHelpersHoldingOutputPipes(t *testing.T) {
	t.Parallel()
	for _, exitCode := range []string{"0", "1"} {
		t.Run("helper-exit-"+exitCode, func(t *testing.T) {
			t.Parallel()
			repository, _ := memberFolder(t, "project", map[string][]byte{"data": []byte("fixture")})
			bin := t.TempDir()
			marker := filepath.Join(bin, "helper-finished")
			// Finish the remote-helper protocol so git exits before its network
			// deadline, leaving only the descendant holding its stderr open.
			helper := `#!/bin/sh
read -r command
[ "$command" = capabilities ] || exit 2
printf '\n'
read -r command
[ "$command" = list ] || exit 3
printf '\n'
echo completed > "$FID_TIMEOUT_MARKER.protocol"
(sleep 1; echo survived > "$FID_TIMEOUT_MARKER") >/dev/null &
exit "$FID_TIMEOUT_HELPER_EXIT"
`
			if err := os.WriteFile(filepath.Join(bin, "git-remote-fidtimeout"), []byte(helper), 0o700); err != nil {
				t.Fatal(err)
			}
			environment := append(repository.environment, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"FID_TIMEOUT_MARKER="+marker, "FID_TIMEOUT_HELPER_EXIT="+exitCode, "GIT_ALLOW_PROTOCOL=fidtimeout")
			err := streamGitWithTimeout(repository.workingDir, environment, nil, io.Discard, 2*time.Second,
				"--git-dir="+repository.gitDir, "ls-remote", "fidtimeout::offline")
			if exitCode == "0" {
				if !errors.Is(err, exec.ErrWaitDelay) {
					t.Fatalf("git = %v, want successful exit followed by the pipe-wait timeout", err)
				}
			} else {
				var exitError *exec.ExitError
				if !errors.As(err, &exitError) || errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("git = %v, want unsuccessful exit before the network deadline", err)
				}
			}
			if _, err := os.Stat(marker + ".protocol"); err != nil {
				t.Fatalf("helper never completed its protocol: %v", err)
			}
			time.Sleep(1100 * time.Millisecond)
			if _, err := os.Lstat(marker); !os.IsNotExist(err) {
				t.Fatalf("transport descendant survived git's exit and created its marker: %v", err)
			}
		})
	}
}
