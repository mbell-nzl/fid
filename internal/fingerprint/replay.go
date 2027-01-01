package fingerprint

import (
	"bytes"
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
	return matchesReplay(root, base, head, candidateBase, candidateHead, nil, false)
}

// MatchesReplayPaths applies only the selected paths of the recorded delta.
// All other paths in its comparison tree retain their base contents, so
// unrelated earlier epic tasks cannot obscure a replay of a repair.
func MatchesReplayPaths(root, base, head, candidateBase, candidateHead string, paths []string) (bool, error) {
	if len(paths) == 0 {
		return false, fmt.Errorf("replay requires selected paths")
	}
	return matchesReplay(root, base, head, candidateBase, candidateHead, paths, false)
}

// MatchesReplayTree uses Git's automatic merge tree as the comparison
// base. Its delta to the resolved head contains just the repair's own edits.
func MatchesReplayTree(root, tree, head, candidateBase, candidateHead string) (bool, error) {
	return matchesReplay(root, tree, head, candidateBase, candidateHead, nil, true)
}

func matchesReplay(root, base, head, candidateBase, candidateHead string, paths []string, baseTree bool) (bool, error) {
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
	if baseTree {
		base, err = replaySide(view, "", base)
		if err != nil {
			return false, err
		}
	}
	if err := checkCommits(view, base, head); err != nil {
		return false, err
	}
	if err := checkCommits(view, candidateBase, candidateHead); err != nil {
		return false, err
	}
	replayTree := head
	if paths != nil {
		replayTree, err = scopedReplayTree(view, base, head, paths)
		if err != nil {
			return false, err
		}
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
	theirs, err := replaySide(view, base, replayTree)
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

// replaySide creates a scratch commit with the given tree and optional parent.
// It gives merge-tree an exact comparison base even on Git versions without
// merge-tree's --merge-base option.
func replaySide(view, base, commit string) (string, error) {
	args := []string{"-c", "user.name=fid replay", "-c", "user.email=fid@example.invalid", "commit-tree", commit + "^{tree}", "-m", "Replay comparison"}
	if base != "" {
		args = append(args, "-p", base)
	}
	out, err := runGit(view, nil, 1024, args...)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(out))
	if !oid.MatchString(id) {
		return "", fmt.Errorf("git returned an invalid scratch commit")
	}
	return id, nil
}

// Build the selected delta in the disposable index. Literal, NUL-terminated
// names preserve deletes, additions, modes and paths containing Git syntax.
func scopedReplayTree(view, base, head string, paths []string) (string, error) {
	if _, err := runGit(view, nil, 1024, "read-tree", base); err != nil {
		return "", err
	}
	selected := make(map[string]bool, len(paths))
	for _, path := range paths {
		selected[path] = true
	}
	if _, err := runGit(view, []byte(strings.Join(paths, "\x00")+"\x00"), 1024, "update-index", "--force-remove", "-z", "--stdin"); err != nil {
		return "", err
	}
	args := append([]string{"--literal-pathspecs", "ls-tree", "-r", "-z", "--full-tree", head, "--"}, paths...)
	entries, err := runGit(view, nil, MaxDiffBytes, args...)
	if err != nil {
		return "", err
	}
	var replacement bytes.Buffer
	for _, entry := range bytes.Split(entries, []byte{0}) {
		_, name, ok := bytes.Cut(entry, []byte{'\t'})
		if ok && selected[string(name)] {
			replacement.Write(entry)
			replacement.WriteByte(0)
		}
	}
	if _, err := runGit(view, replacement.Bytes(), 1024, "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}
	tree, err := runGit(view, nil, 1024, "write-tree")
	return strings.TrimSpace(string(tree)), err
}
