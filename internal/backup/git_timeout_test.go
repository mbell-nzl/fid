package backup

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The shell owns descriptor 9. Python takes a flock on that shared open file
// description, so the shell and its descendants keep the lock after Python
// exits. Python is already required by the repository's test runner.
const lockTransportHelper = `exec 9>"$FID_TIMEOUT_MARKER.lock"
python3 -c 'import fcntl; fcntl.flock(9, fcntl.LOCK_EX)' || exit 4
`

func assertTransportLockReleased(t *testing.T, marker string) {
	t.Helper()
	file, err := os.OpenFile(marker+".lock", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatalf("transport lock still held after git returned: %v", err)
	}
}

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
			helper := "#!/bin/sh\n" + lockTransportHelper + "echo started > \"$FID_TIMEOUT_MARKER.started\"\n(sleep 3; echo survived > \"$FID_TIMEOUT_MARKER\") &\nwait\n"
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
			err = gitWithTimeout(time.Second).stream(repository.workingDir, environment, nil, io.Discard, args...)
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "timed out") {
				t.Fatalf("%s = %v, want a deadline error naming the timeout", verb, err)
			}
			assertTransportLockReleased(t, marker)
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
	err := gitWithTimeout(-time.Second).stream(repository.workingDir, repository.environment, nil, &output,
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
	err := gitWithTimeout(500*time.Millisecond).stream(repository.workingDir, environment, nil, io.Discard,
		"--git-dir="+repository.gitDir, "ls-remote", "fidtimeout::offline")
	if err == nil {
		t.Fatal("broken transport succeeded")
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatalf("git left its transport descendant running after the pipe wait: %v", err)
	}
}

func TestGitNetworkSuccessWaitsForSlowOutputClose(t *testing.T) {
	t.Parallel()
	repository, oid := memberFolder(t, "project", map[string][]byte{"data": []byte("fixture")})
	bin := t.TempDir()
	marker := filepath.Join(bin, "helper-finished")
	// Git finishes successfully, but a helper descendant retains its stderr
	// briefly after the protocol ends, as can happen on a busy machine.
	helper := `#!/bin/sh
read -r command
[ "$command" = capabilities ] || exit 2
printf '\n'
read -r command
[ "$command" = list ] || exit 3
printf '%s refs/heads/main\n\n' "$FID_TIMEOUT_OID"
(sleep 0.5; echo finished >&2; echo finished > "$FID_TIMEOUT_MARKER") >/dev/null &
exit 0
`
	if err := os.WriteFile(filepath.Join(bin, "git-remote-fidtimeout"), []byte(helper), 0o700); err != nil {
		t.Fatal(err)
	}
	environment := append(repository.environment, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FID_TIMEOUT_MARKER="+marker, "FID_TIMEOUT_OID="+oid, "GIT_ALLOW_PROTOCOL=fidtimeout")
	var output strings.Builder
	err := gitWithTimeout(4*time.Second).stream(repository.workingDir, environment, nil, &output,
		"--git-dir="+repository.gitDir, "ls-remote", "fidtimeout::offline")
	if err != nil || output.String() != oid+"\trefs/heads/main\n" {
		t.Fatalf("git = %q, %v; want the remote ref and success", output.String(), err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "finished\n" {
		t.Fatalf("helper completion = %q, %v; want completion before git returns", data, err)
	}
}

func TestGitNetworkSuccessStopsHelpersWithClosedPipes(t *testing.T) {
	t.Parallel()
	repository, _ := memberFolder(t, "project", map[string][]byte{"data": []byte("fixture")})
	bin := t.TempDir()
	marker := filepath.Join(bin, "helper-finished")
	// A transport descendant can close both output streams and still be
	// running. A successful git exit must stop that descendant too.
	helper := "#!/bin/sh\n" + lockTransportHelper + `read -r command
[ "$command" = capabilities ] || exit 2
printf '\n'
read -r command
[ "$command" = list ] || exit 3
printf '\n'
(sleep 1; echo survived > "$FID_TIMEOUT_MARKER") </dev/null >/dev/null 2>&1 &
exit 0
`
	if err := os.WriteFile(filepath.Join(bin, "git-remote-fidtimeout"), []byte(helper), 0o700); err != nil {
		t.Fatal(err)
	}
	environment := append(repository.environment, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FID_TIMEOUT_MARKER="+marker, "GIT_ALLOW_PROTOCOL=fidtimeout")
	err := gitWithTimeout(4*time.Second).stream(repository.workingDir, environment, nil, io.Discard,
		"--git-dir="+repository.gitDir, "ls-remote", "fidtimeout::offline")
	if err != nil {
		t.Fatalf("git = %v, want success", err)
	}
	assertTransportLockReleased(t, marker)
	time.Sleep(1100 * time.Millisecond)
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatalf("transport descendant survived successful exit: %v", err)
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
			// deadline, leaving only the descendant holding its stderr open. A
			// successful git exit gives the descendant the rest of the deadline
			// to finish, so make it hold the pipe beyond that deadline.
			delay := 1
			if exitCode == "0" {
				delay = 3
			}
			helper := "#!/bin/sh\n" + lockTransportHelper + `read -r command
[ "$command" = capabilities ] || exit 2
printf '\n'
read -r command
[ "$command" = list ] || exit 3
printf '\n'
echo completed > "$FID_TIMEOUT_MARKER.protocol"
(sleep "$FID_TIMEOUT_DELAY"; echo survived > "$FID_TIMEOUT_MARKER") >/dev/null &
exit "$FID_TIMEOUT_HELPER_EXIT"
`
			if err := os.WriteFile(filepath.Join(bin, "git-remote-fidtimeout"), []byte(helper), 0o700); err != nil {
				t.Fatal(err)
			}
			environment := append(repository.environment, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"FID_TIMEOUT_MARKER="+marker, "FID_TIMEOUT_HELPER_EXIT="+exitCode, "FID_TIMEOUT_DELAY="+strconv.Itoa(delay), "GIT_ALLOW_PROTOCOL=fidtimeout")
			started := time.Now()
			err := gitWithTimeout(2*time.Second).stream(repository.workingDir, environment, nil, io.Discard,
				"--git-dir="+repository.gitDir, "ls-remote", "fidtimeout::offline")
			assertTransportLockReleased(t, marker)
			if exitCode == "0" {
				if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "timed out") {
					t.Fatalf("git = %v, want successful exit followed by the network deadline", err)
				}
				if elapsed := time.Since(started); elapsed < 2*time.Second || elapsed > 3*time.Second {
					t.Fatalf("git took %s, want its inherited pipes bounded by the network deadline", elapsed)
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
			time.Sleep(time.Duration(delay)*time.Second + 100*time.Millisecond)
			if _, err := os.Lstat(marker); !os.IsNotExist(err) {
				t.Fatalf("transport descendant survived git's exit and created its marker: %v", err)
			}
		})
	}
}
