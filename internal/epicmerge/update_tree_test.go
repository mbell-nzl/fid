package epicmerge_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestMain(m *testing.M) { os.Exit(gittest.Main(m)) }

func TestUpdateTreeRequiresGitCleanMergeAndExactParents(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", name)
		git("commit", "-m", name)
	}
	write("shared", "original\n")
	start := git("rev-parse", "HEAD")
	write("main", "main\n")
	main := git("rev-parse", "HEAD")
	git("checkout", "--detach", start)
	write("epic", "epic\n")
	base := git("rev-parse", "HEAD")
	git("merge", "--no-ff", "--no-edit", main)
	head := git("rev-parse", "HEAD")
	tree := git("rev-parse", "HEAD^{tree}")
	got, err := epicmerge.InspectUpdateTree(root, base, main)
	if err != nil || got.Tree != tree || len(got.Conflicts) != 0 {
		t.Fatalf("clean update evidence = %+v, %v", got, err)
	}
	if err := epicmerge.VerifyCleanUpdate(root, base, main, head, got); err != nil {
		t.Fatal(err)
	}
	wrongTree := git("commit-tree", git("rev-parse", base+"^{tree}"), "-p", base, "-p", main, "-m", "Wrong tree, right parents")
	if err := epicmerge.VerifyCleanUpdate(root, base, main, wrongTree, got); err == nil {
		t.Fatal("wrong tree passed with correct parents")
	}
	wrongParents := git("commit-tree", tree, "-p", main, "-p", base, "-m", "Right tree, wrong parents")
	if err := epicmerge.VerifyCleanUpdate(root, base, main, wrongParents, got); err == nil {
		t.Fatal("right tree passed with wrong parents")
	}
	write("edited", "not part of Git's merge\n")
	if err := epicmerge.VerifyCleanUpdate(root, base, main, git("rev-parse", "HEAD"), got); err == nil {
		t.Fatal("edited merge passed clean update")
	}
	git("checkout", "--detach", main)
	write("shared", "main edit\n")
	main = git("rev-parse", "HEAD")
	git("checkout", "--detach", base)
	write("shared", "epic edit\n")
	base = git("rev-parse", "HEAD")
	got, err = epicmerge.InspectUpdateTree(root, base, main)
	if err != nil || len(got.Conflicts) != 1 || got.Conflicts[0] != "shared" {
		t.Fatalf("conflict evidence = %+v, %v", got, err)
	}
}
