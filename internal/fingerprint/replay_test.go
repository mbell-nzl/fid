package fingerprint_test

import (
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestMatchesReplay(t *testing.T) {
	t.Parallel()
	const original = "comment\n\nvalue = 1\n"
	for _, scenario := range []struct {
		name, parent, candidate string
		match                   bool
	}{
		{"clean replay", "new comment\n\nvalue = 1\n", "new comment\n\nvalue = 2\n", true},
		{"different clean change", "new comment\n\nvalue = 1\n", "new comment\n\nvalue = 3\n", false},
		{"conflicting change", "comment\n\nvalue = 3\n", "comment\n\nvalue = 2\n", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			root := gittest.NewWorkspace(t)
			write(t, root, "file", original)
			common := commit(t, root)
			// Only replay the second task commit. The actual graph
			// merge-base predates this first, unrelated task change.
			write(t, root, "earlier", "Earlier task work\n")
			base := commit(t, root)
			write(t, root, "file", "comment\n\nvalue = 2\n")
			head := commit(t, root)
			git(t, root, "checkout", "-q", "--detach", common)
			write(t, root, "file", scenario.parent)
			parent := commit(t, root)
			write(t, root, "file", scenario.candidate)
			candidate := commit(t, root)

			// Leave an unrelated worktree edit in place. In the nonmatching
			// clean case the result of merging is a new blob and tree, so
			// even an object-only write to the real repository is observable.
			write(t, root, "file", "uncommitted edit\n")
			status := git(t, root, "status", "--porcelain")
			objects := git(t, root, "count-objects", "-v")
			got, err := fingerprint.MatchesReplay(root, base, head, parent, candidate)
			if err != nil || got != scenario.match {
				t.Fatalf("replay match = %v, %v; want %v", got, err, scenario.match)
			}
			if after := git(t, root, "count-objects", "-v"); after != objects {
				t.Fatalf("replay changed the source object store: %s -> %s", objects, after)
			}
			if after := git(t, root, "status", "--porcelain"); after != status {
				t.Fatalf("replay changed worktree status: %q -> %q", status, after)
			}
		})
	}
}

func TestMatchesReplayRefusesMissingObject(t *testing.T) {
	t.Parallel()
	root, base := fixture(t)
	write(t, root, "file", "after\n")
	head := commit(t, root)
	match, err := fingerprint.MatchesReplay(root, base, head, base, strings.Repeat("1", 40))
	if err == nil || match || !strings.Contains(err.Error(), "unavailable locally") {
		t.Fatalf("missing replay candidate returned match=%v, err=%v", match, err)
	}
}

//nolint:paralleltest // Installs a git shim on PATH for a real child-process failure.
func TestMatchesReplayRefusesMergeFailure(t *testing.T) {
	root, base := fixture(t)
	write(t, root, "file", "after\n")
	head := commit(t, root)
	installGitShim(t)
	t.Setenv("FID_TEST_GIT_MODE", "replay-failed")
	match, err := fingerprint.MatchesReplay(root, base, head, base, head)
	if err == nil || match || !strings.Contains(err.Error(), "replay merge unavailable") {
		t.Fatalf("failed merge returned match=%v, err=%v", match, err)
	}
}
