package project

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestObserveRepositoryNotARepositoryReason(t *testing.T) {
	t.Parallel()
	_, err := ObserveRepository(t.TempDir())
	var unavailable *RepositoryUnavailableError
	if !errors.Is(err, ErrUnsafeRepository) || !errors.As(err, &unavailable) {
		t.Fatalf("error = %v, want typed unsafe repository", err)
	}
	if unavailable.Reason != "not-a-repository" || unavailable.Detail == "" {
		t.Fatalf("unavailable = %#v", unavailable)
	}
}

func TestRepositoryUnavailableCauseFixtures(t *testing.T) {
	t.Parallel()
	git := func(root string, args ...string) {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", root}, args...)...)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	root := t.TempDir()
	git(root, "init", "-q")
	assertRepositoryReason(t, root, "not-a-repository") // unborn HEAD
	git(root, "config", "user.name", "Source observer")
	git(root, "config", "user.email", "observer@example.test")
	path := filepath.Join(root, "tracked.txt")
	if err := os.WriteFile(path, []byte("tracked\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(root, "add", "tracked.txt")
	git(root, "commit", "-qm", "base")
	git(root, "update-index", "--assume-unchanged", "tracked.txt")
	assertRepositoryReason(t, root, "tracked-flags")
	git(root, "update-index", "--no-assume-unchanged", "tracked.txt")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	assertRepositoryReason(t, root, "unsafe-path")
}

func TestRepositoryCaptureChangeReason(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name  string
		heads []string
		want  string
	}{
		{"never settles", []string{"a", "b", "b", "c", "c", "d", "d", "e"}, ""},
		{"settles on fourth pair", []string{"a", "b", "b", "c", "c", "d", "e", "e"}, "e"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			reads := 0
			started := time.Now()
			observation, err := captureRepository(func() (Observation, error) {
				if reads == len(scenario.heads) {
					t.Fatal("capture exceeded the four-pair budget")
				}
				head := scenario.heads[reads]
				reads++
				return Observation{HeadOID: head}, nil
			})
			if reads != len(scenario.heads) {
				t.Fatalf("capture = %v, reads %d, want %d", err, reads, len(scenario.heads))
			}
			if elapsed := time.Since(started); elapsed < 3*time.Second {
				t.Fatalf("four attempts took %s, want three one-second waits", elapsed)
			}
			if scenario.want != "" {
				if err != nil || observation.HeadOID != scenario.want {
					t.Fatalf("capture = %#v, %v, want the settled pair %s", observation, err, scenario.want)
				}
			} else {
				var unavailable *RepositoryUnavailableError
				if !errors.As(err, &unavailable) || unavailable.Reason != "changed-during-capture" || observation.HeadOID != "" {
					t.Fatalf("capture = %#v, %v, want an unavailable observation", observation, err)
				}
			}
		})
	}
}

func TestRepositoryCaptureDoesNotRetryUnsafePath(t *testing.T) {
	t.Parallel()
	reads := 0
	_, err := captureRepository(func() (Observation, error) {
		reads++
		return Observation{}, unsafeRepositoryReason("unsafe-path", "unsupported path")
	})
	var unavailable *RepositoryUnavailableError
	if reads != 1 || !errors.As(err, &unavailable) || unavailable.Reason != "unsafe-path" {
		t.Fatalf("unsafe path capture = %v, reads %d, want one refusal", err, reads)
	}
}

func TestRepositoryUnmergedAndSizeClassification(t *testing.T) {
	t.Parallel()
	_, err := parseUnmergedPaths([]string{"100644 deadbeef 1\t../invalid"})
	var unavailable *RepositoryUnavailableError
	if !errors.As(err, &unavailable) || unavailable.Reason != "unmerged-paths" || unavailable.Detail != "invalid unmerged path" {
		t.Fatalf("unmerged parser = %v", err)
	}
	if err := checkRepositoryOutputSize(maxRepositoryOutputBytes); err != nil {
		t.Fatalf("limit boundary: %v", err)
	}
	err = checkRepositoryOutputSize(maxRepositoryOutputBytes + 1)
	if !errors.As(err, &unavailable) || unavailable.Reason != "unsafe-path" {
		t.Fatalf("oversize output = %v", err)
	}
	commandFailure := unsafeRepository("list unmerged entries: %v", errors.New("ls-files failed"))
	if !errors.As(commandFailure, &unavailable) || unavailable.Reason != "changed-during-capture" {
		t.Fatalf("ls-files failure = %v", commandFailure)
	}
}

func assertRepositoryReason(t *testing.T, root, reason string) {
	t.Helper()
	_, err := ObserveRepository(root)
	var unavailable *RepositoryUnavailableError
	if !errors.As(err, &unavailable) || !errors.Is(err, ErrUnsafeRepository) || unavailable.Reason != reason {
		t.Fatalf("repository error = %v, want %s", err, reason)
	}
}
