package defaultconflict

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/policy"
)

func TestMain(m *testing.M) { os.Exit(gittest.Main(m)) }

func TestInspectPreservesGitPathBytes(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	git := func(args ...string) string {
		t.Helper()
		return conflictGit(t, root, args...)
	}
	git("commit", "--allow-empty", "-qm", "Base")
	git("branch", "base")
	paths := []string{"line\nname", "x💛", "x\xff"}
	commit := func(content string) {
		t.Helper()
		for _, path := range paths {
			if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		git("add", ".")
		git("commit", "-qm", content)
	}
	commit("Builder\n")
	head := git("rev-parse", "HEAD")
	git("checkout", "--detach", "base")
	commit("Default\n")
	git("update-ref", "refs/remotes/origin/trunk", "HEAD")
	git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	got, err := Inspect(root, "HOF-abcdef", head)
	if err != nil || got == nil || !reflect.DeepEqual(got.ConflictingPaths, paths) || !reflect.DeepEqual(policy.PathsFromBytes(got.PathBytes), paths) {
		t.Fatalf("conflicting paths=%+v/%v", got, err)
	}
	if git("status", "--porcelain") != "" || git("rev-parse", "HEAD") != got.DefaultCommit {
		t.Fatal("merge test changed checkout")
	}
}

func TestInspectMergeWithDriverOutput(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, driver string
		conflict     bool
	}{
		{"keeps current side", "printf diagnostic", false},
		{"takes other side", "printf diagnostic; cp %B %A", false},
		{"same result both ways", "printf diagnostic; printf 'default\\n' > %A", false},
		{"conflicts in update direction", "printf diagnostic; grep -qx default %A", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := gittest.NewWorkspace(t)
			git := func(args ...string) string {
				t.Helper()
				return conflictGit(t, root, args...)
			}
			write := func(path, content string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			write(".gitattributes", "file merge=fixture\n")
			write("file", "base\n")
			git("add", ".")
			git("commit", "-qm", "Base")
			base := git("rev-parse", "HEAD")
			write("file", "builder\n")
			git("commit", "-qam", "Builder")
			head := git("rev-parse", "HEAD")
			git("checkout", "--detach", base)
			write("file", "default\n")
			git("commit", "-qam", "Default")
			git("update-ref", "refs/remotes/origin/trunk", "HEAD")
			git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
			git("config", "merge.fixture.driver", tc.driver)
			got, err := InspectMerge(root, "HOF-abcdef", head)
			if err != nil || (got.Conflict != nil) != tc.conflict {
				t.Fatalf("inspection=%+v/%v, want conflict=%t", got, err, tc.conflict)
			}
			if tc.conflict && (got.Conflict.Head != head || !reflect.DeepEqual(got.Conflict.ConflictingPaths, []string{"file"})) {
				t.Fatalf("wrong update-direction conflict evidence: %+v", got.Conflict)
			}
		})
	}
}

func TestInspectMergeIgnoresReviewedTreeHistory(t *testing.T) {
	t.Parallel()
	for _, merged := range []bool{false, true} {
		name := "before base only"
		if merged {
			name = "after base as well"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := gittest.NewWorkspace(t)
			git := func(args ...string) string {
				t.Helper()
				return conflictGit(t, root, args...)
			}
			write := func(path, content string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			write("file", "original\n")
			git("add", ".")
			git("commit", "-qm", "Original tree")
			write("file", "base\n")
			git("commit", "-qam", "Base")
			base := git("rev-parse", "HEAD")
			git("revert", "--no-edit", base)
			head := git("rev-parse", "HEAD")
			git("checkout", "--detach", base)
			if merged {
				git("merge", "--squash", head)
				git("commit", "-qm", "Integrate reviewed tree")
				// A subsequent edit would conflict with another merge of
				// the reviewed head. Local inspection still reports that conflict.
				write("file", "later edit\n")
			}
			write("unrelated", "advance default\n")
			git("add", ".")
			git("commit", "-qm", "Advance default")
			git("update-ref", "refs/remotes/origin/trunk", "HEAD")
			git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
			got, err := InspectMerge(root, "HOF-abcdef", head)
			if err != nil || (got.Conflict != nil) != merged {
				t.Fatalf("inspection=%+v/%v, want conflict=%t", got, err, merged)
			}
		})
	}
}

func conflictGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=fid test", "-c", "user.email=fid@example.test"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
