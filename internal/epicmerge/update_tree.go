package epicmerge

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/lockguard"
)

// UpdateTree describes Git's own merge of the accounted epic base and the
// fetched default commit. Even on a conflict Git writes a tree, which records
// the automatic portions of the merge for comparison with a repair.
type UpdateTree struct {
	Tree      string   `json:"tree"`
	Conflicts []string `json:"conflicts"`
}

func InspectUpdateTree(root, base, main string) (UpdateTree, error) {
	if err := lockguard.Check("Git epic update inspection"); err != nil {
		return UpdateTree{}, err
	}
	if !oid.MatchString(base) || !oid.MatchString(main) {
		return UpdateTree{}, fmt.Errorf("invalid epic update endpoints")
	}
	cmd := exec.Command("git", "-C", root, "merge-tree", "--write-tree", "--name-only", "-z", "--no-messages", base, main)
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_GRAFT_FILE="+os.DevNull, "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return UpdateTree{}, fmt.Errorf("inspect epic update: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	fields := bytes.Split(out, []byte{0})
	result := UpdateTree{Tree: strings.TrimSpace(string(fields[0])), Conflicts: []string{}}
	if !oid.MatchString(result.Tree) {
		return UpdateTree{}, fmt.Errorf("git did not return an epic update tree")
	}
	for _, field := range fields[1:] {
		if len(field) == 0 {
			break
		}
		result.Conflicts = append(result.Conflicts, string(field))
	}
	slices.Sort(result.Conflicts)
	if (err != nil) != (len(result.Conflicts) != 0) {
		return UpdateTree{}, fmt.Errorf("git returned inconsistent epic update conflict evidence")
	}
	return result, nil
}

// VerifyCleanUpdate requires a proposal consisting only of the exact merge
// of the two pinned tips. A PR must be up to date with the epic base, hence
// the proposal itself is a merge commit before GitHub merges the PR.
func VerifyCleanUpdate(root, base, main, head string, expected UpdateTree) error {
	if len(expected.Conflicts) != 0 || !oid.MatchString(head) || !oid.MatchString(base) || !oid.MatchString(main) || !oid.MatchString(expected.Tree) {
		return fmt.Errorf("epic update needs reviewed repair work")
	}
	facts, err := historyGit(root, "show", "-s", "--no-notes", "--no-show-signature", "--format=%T %P", head)
	if err != nil {
		return err
	}
	if !slices.Equal(strings.Fields(facts), []string{expected.Tree, base, main}) {
		return fmt.Errorf("epic update proposal differs from Git's clean merge tree or parents")
	}
	return nil
}

// UpdateNeeded uses the immutable tips; an already included main commit
// requires no new merge receipt.
func UpdateNeeded(root, base, main string) (bool, error) {
	common, err := historyGit(root, "merge-base", base, main)
	return common != main, err
}

// RecreateRepairTree materializes the recorded comparison tree in a clone
// where it may be missing or pruned. Recheck the pinned result before any
// path comparison. A merge driver may run, so callers must be outside the
// journal lock.
func RecreateRepairTree(root string, repair *epicrun.Repair) error {
	if repair == nil {
		return nil
	}
	tree, err := InspectUpdateTree(root, repair.Base, repair.Main.Commit)
	if err != nil {
		return err
	}
	if tree.Tree != repair.Tree || !slices.Equal(tree.Conflicts, repair.Conflicts) {
		return fmt.Errorf("git merge tree has changed since repair %s was created", repair.RepairID)
	}
	return nil
}
