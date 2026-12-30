package fingerprint

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// MatchesReplay tests whether a clean three-way application of a committed
// delta gives exactly the candidate tree. Unlike a review fingerprint, this
// tolerates changes to surrounding context. All merge output is disposable.
func MatchesReplay(root, base, head, candidateBase, candidateHead string) (bool, error) {
	for _, commit := range []string{base, head, candidateBase, candidateHead} {
		if !oid.MatchString(commit) {
			return false, fmt.Errorf("replay requires full lowercase 40-hex commit IDs")
		}
	}
	view, err := objectView(root, candidateBase, true)
	if err != nil {
		return false, err
	}
	defer func() { _ = os.RemoveAll(view) }()
	if err := checkCommits(view, base, head); err != nil {
		return false, err
	}
	if err := checkCommits(view, candidateBase, candidateHead); err != nil {
		return false, err
	}
	if err := prepareAttributes(view, candidateBase); err != nil {
		return false, err
	}
	want, err := runGit(view, nil, 1024, "rev-parse", "--verify", candidateHead+"^{tree}")
	if err != nil {
		return false, err
	}
	// The delta's recorded base may differ from the graph's merge-base.
	// Give both trees that parent in the private object store, so Git uses
	// exactly that base with the project's existing merge-tree invocation.
	ours, err := replaySide(view, base, candidateBase)
	if err != nil {
		return false, err
	}
	theirs, err := replaySide(view, base, head)
	if err != nil {
		return false, err
	}
	merged, err := runGit(view, nil, MaxDiffBytes, "merge-tree", "--write-tree", "--name-only", "--no-messages", ours, theirs)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return false, nil // Git reports merge conflicts.
		}
		return false, err
	}
	tree := strings.TrimSpace(string(merged))
	if !oid.MatchString(tree) {
		return false, fmt.Errorf("git returned an invalid replay tree")
	}
	return tree == strings.TrimSpace(string(want)), nil
}

// replaySide creates a scratch commit with the given tree and sole parent.
// It gives merge-tree an exact comparison base even on Git versions without
// merge-tree's --merge-base option.
func replaySide(view, base, commit string) (string, error) {
	out, err := runGit(view, nil, 1024, "-c", "user.name=fid replay", "-c", "user.email=fid@example.invalid",
		"commit-tree", commit+"^{tree}", "-p", base, "-m", "Replay comparison")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(out))
	if !oid.MatchString(id) {
		return "", fmt.Errorf("git returned an invalid scratch commit")
	}
	return id, nil
}
