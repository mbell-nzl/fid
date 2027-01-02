package epicmerge

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/policy"
)

func TestRepairReplayExcludesPriorEpicEditsInSameFile(t *testing.T) {
	t.Parallel()
	root, git, write := repairHistoryRepository(t)
	const middle = "\n1\n2\n3\n4\n5\n6\n7\n8\n"
	original := "original" + middle + "before repair\n"
	repaired := "original" + middle + "after repair\n"
	start := write("shared.go", original)
	// Main independently made and undid this edit before the repair's pin.
	// That source history must remain exempt from replay detection.
	write("shared.go", repaired)
	write("shared.go", original)
	main := write("main.md", "independent main work\n")
	git("checkout", "--detach", start)
	base := write("shared.go", "epic edit"+middle+"before repair\n")
	tree, err := InspectUpdateTree(root, base, main)
	if err != nil || len(tree.Conflicts) != 0 {
		t.Fatalf("clean merge tree = %+v, %v", tree, err)
	}
	git("merge", "--no-ff", "--no-edit", main)
	if err := os.WriteFile(filepath.Join(root, "shared.go"), []byte("epic edit"+middle+"after repair\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "shared.go")
	git("commit", "--amend", "--no-edit")
	head := git("rev-parse", "HEAD")
	const task = "FID-repair"
	h := BranchHistory{
		Start: start, Epic: policy.Source{Ref: "origin/epic/FID-epic", Commit: base},
		Repairs:  map[string]epicrun.Update{task: {Base: base, Main: policy.Source{Ref: "origin/main", Commit: main}, Tree: tree.Tree, Conflicts: tree.Conflicts}},
		Handoffs: []taskHandoff{{TaskID: task, View: handoffrecord.View{Base: base, Head: head}}},
	}
	git("checkout", "--detach", main)
	advanced := write("new-main.md", "more independent main work\n")
	h.Default = policy.Source{Ref: "origin/main", Commit: advanced}
	if err := h.AccountMain(root); err != nil {
		t.Fatalf("independent main history was refused: %v", err)
	}
	replayed := write("shared.go", repaired)
	h.Default.Commit = replayed
	if err := h.AccountMain(root); err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), replayed) {
		t.Fatalf("repair-only replay escaped detection: %v", err)
	}
}

func TestRepairReplayOfBinaryResolutionWithoutAutomaticDelta(t *testing.T) {
	t.Parallel()
	root, git, write := repairHistoryRepository(t)
	start := write("baseline.md", "start")
	main := write("shared.bin", "main\x00content")
	git("checkout", "--detach", start)
	write("shared.bin", "epic\x00content")
	base := write("other.go", "unrelated epic work")
	tree, err := InspectUpdateTree(root, base, main)
	if err != nil || len(tree.Conflicts) != 1 || tree.Conflicts[0] != "shared.bin" || tree.Tree != git("rev-parse", base+"^{tree}") {
		t.Fatalf("binary conflict did not preserve the epic tree: %+v, %v", tree, err)
	}
	head := git("commit-tree", tree.Tree, "-p", base, "-p", main, "-m", "Resolve binary conflict")
	const task = "FID-repair"
	h := BranchHistory{
		Start: start, Epic: policy.Source{Ref: "origin/epic/FID-epic", Commit: base},
		Repairs:  map[string]epicrun.Update{task: {Base: base, Main: policy.Source{Ref: "origin/main", Commit: main}, Tree: tree.Tree, Conflicts: tree.Conflicts}},
		Handoffs: []taskHandoff{{TaskID: task, View: handoffrecord.View{Base: base, Head: head}}},
	}
	git("checkout", "--detach", main)
	advanced := write("independent.md", "more independent main work")
	h.Default = policy.Source{Ref: "origin/main", Commit: advanced}
	if err := h.AccountMain(root); err != nil {
		t.Fatalf("independent main history was refused: %v", err)
	}
	replayed := write("shared.bin", "epic\x00content")
	h.Default.Commit = replayed
	if err := h.AccountMain(root); err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), replayed) {
		t.Fatalf("binary resolution replay escaped detection: %v", err)
	}
}

func TestRepairReplayAllowsMainToRestoreItsOwnResolution(t *testing.T) {
	t.Parallel()
	const middle = "\n1\n2\n3\n4\n5\n6\n7\n8\n"
	for _, scenario := range []struct {
		name, original, main, epic, resolved string
		followUp                             bool
	}{
		{"text", "original\n", "main\n", "epic\n", "main\n", false},
		{"binary", "original\x00content", "main\x00content", "epic\x00content", "main\x00content", false},
		{"same-file", "original" + middle + "before\n", "original" + middle + "main\n", "epic edit" + middle + "epic\n", "epic edit" + middle + "main\n", false},
		{"follow-up", "original\n", "main\n", "epic\n", "main\n", true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			root, git, write := repairHistoryRepository(t)
			start := write("shared.go", scenario.original)
			main := write("shared.go", scenario.main)
			git("checkout", "--detach", start)
			write("shared.go", scenario.epic)
			base := write("other.go", "unrelated epic work")
			tree, err := InspectUpdateTree(root, base, main)
			if err != nil || len(tree.Conflicts) != 1 || tree.Conflicts[0] != "shared.go" {
				t.Fatalf("expected shared.go conflict: %+v, %v", tree, err)
			}
			resolution := scenario.resolved
			if scenario.followUp {
				resolution = "provisional conflict resolution\n"
			}
			write("shared.go", resolution)
			head := git("commit-tree", "HEAD^{tree}", "-p", base, "-p", main, "-m", "Resolve conflict")
			if scenario.followUp {
				git("reset", "--hard", head)
				head = write("shared.go", scenario.resolved)
			}
			const task = "FID-repair"
			h := BranchHistory{
				Start: start, Epic: policy.Source{Ref: "origin/epic/FID-epic", Commit: base},
				Repairs:  map[string]epicrun.Update{task: {Base: base, Main: policy.Source{Ref: "origin/main", Commit: main}, Tree: tree.Tree, Conflicts: tree.Conflicts}},
				Handoffs: []taskHandoff{{TaskID: task, View: handoffrecord.View{Base: base, Head: head}}},
			}
			git("checkout", "--detach", main)
			write("shared.go", "independent main edit\n")
			restored := write("shared.go", scenario.main)
			h.Default = policy.Source{Ref: "origin/main", Commit: restored}
			if err := h.AccountMain(root); err != nil {
				t.Fatalf("main restoring its own pinned content without any epic work was refused: %v", err)
			}
			if scenario.followUp {
				replayed := write("shared.go", resolution)
				h.Default.Commit = replayed
				if err := h.AccountMain(root); err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), replayed) {
					t.Fatalf("superseded conflict resolution replay escaped detection: %v", err)
				}
			}
			git("checkout", "--detach", restored)
			git("commit", "--allow-empty", "-m", "(cherry picked from commit "+head+")")
			h.Default.Commit = git("rev-parse", "HEAD")
			if err := h.AccountMain(root); err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), "named as a cherry-pick source") {
				t.Fatalf("explicit repair source escaped detection: %v", err)
			}
		})
	}
}

func repairHistoryRepository(t *testing.T) (string, func(...string) string, func(string, string) string) {
	t.Helper()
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
	write := func(name, content string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", name)
		git("commit", "-m", name)
		return git("rev-parse", "HEAD")
	}
	return root, git, write
}

// A landing fix starts after main was incorporated. Its work is subject to
// the ordinary task comparison, including a matching commit on main since
// the run started. It has no incoming main changes to exempt as an update.
func TestLandingFixHistoryUsesOrdinaryTaskComparison(t *testing.T) {
	t.Parallel()
	root, git, write := repairHistoryRepository(t)
	start := write("shared.go", "before\n")
	replayed := write("shared.go", "after\n")
	main := write("shared.go", "before\n")
	git("checkout", "--detach", main)
	base := write("unrelated.md", "prior epic work\n")
	head := write("shared.go", "after\n")
	const task = "FID-fix"
	h := BranchHistory{
		Start: start, Epic: policy.Source{Ref: "origin/epic/FID-epic", Commit: base},
		Default: policy.Source{Ref: "origin/main", Commit: main},
		Repairs: map[string]epicrun.Update{task: {Base: base, Main: policy.Source{Ref: "origin/main", Commit: main},
			Tree: git("rev-parse", base+"^{tree}"), Conflicts: []string{}, LandingFix: &epicrun.LandingFix{ReviewID: "ELR-review"}}},
		Handoffs: []taskHandoff{{TaskID: task, View: handoffrecord.View{Base: base, Head: head}}},
	}
	if err := h.AccountMain(root); err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), replayed) {
		t.Fatalf("landing fix improperly exempted a matching main commit: %v", err)
	}
}
