// Package defaultconflict tests a hand-off against the locally known default
// branch. It never fetches or changes the worktree, index or refs.
package defaultconflict

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/lockguard"
	"github.com/mbell-nzl/fid/internal/policy"
)

// Evidence is the optional reason next returns approved work to its builder.
// PathBytes preserves non-UTF-8 Git names alongside the readable paths.
type Evidence struct {
	Cause            string   `json:"cause"`
	DefaultRef       string   `json:"default_ref"`
	DefaultCommit    string   `json:"default_commit"`
	HandoffID        string   `json:"handoff_id"`
	Head             string   `json:"head"`
	ConflictingPaths []string `json:"conflicting_paths"`
	PathBytes        [][]byte `json:"conflicting_path_bytes,omitempty"`
}

// Record keeps the fingerprint observation needed for admission without git.
type Record struct {
	Evidence
	Binding fingerprint.Result `json:"binding"`
	// Policy records the trusted merge policy and update cap for a
	// default-behind return. Conflict returns need no policy snapshot here.
	Policy *policy.Effective `json:"policy,omitempty"`
}

// Inspection distinguishes clean updates from merges that would leave the
// observed default tree unchanged in both directions. Only conflicts become
// conflict evidence.
type Inspection struct {
	Source           policy.Source
	Conflict         *Evidence
	DefaultUnchanged bool
}

// Inspect uses the same origin/HEAD resolution as policy. A missing ref or
// object is unavailable evidence, never proof of a conflict.
func Inspect(root, handoff, head string) (*Evidence, error) {
	result, err := InspectMerge(root, handoff, "", head)
	return result.Conflict, err
}

// InspectMerge compares clean merge previews with the default tree when the
// hand-off base differs from the default. An empty base requests only conflicts.
func InspectMerge(root, handoff, base, head string) (Inspection, error) {
	if err := lockguard.Check("Git merge inspection"); err != nil {
		return Inspection{}, err
	}
	source, err := policy.DefaultSource(root)
	if err != nil {
		return Inspection{}, err
	}
	preview, evidence, err := inspect(root, handoff, head, source, false)
	result := Inspection{Source: source, Conflict: evidence}
	if err != nil || evidence != nil || base == "" || base == source.Commit {
		return result, err
	}
	cmd := exec.Command("git", "-C", root, "rev-parse", "--verify", source.Commit+"^{tree}")
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return Inspection{}, fmt.Errorf("local default tree unavailable: %w: %s", err, strings.TrimSpace(string(out)))
	}
	// Configured merge drivers may write diagnostics before Git emits the
	// preview's tree ID. The final hash is the result of the merge.
	defaultTree := strings.TrimSpace(string(out))
	if !strings.HasSuffix(preview, defaultTree) {
		return result, nil
	}
	// A merge driver can retain its current side. Before withholding an
	// update, confirm that the loop's actual merge direction would also leave
	// the default tree unchanged.
	preview, result.Conflict, err = inspect(root, handoff, head, source, true)
	if err == nil && result.Conflict == nil {
		result.DefaultUnchanged = strings.HasSuffix(preview, defaultTree)
	}
	return result, err
}

func inspect(root, handoff, head string, source policy.Source, taskFirst bool) (string, *Evidence, error) {
	ours, theirs := source.Commit, head
	if taskFirst {
		ours, theirs = head, source.Commit
	}
	cmd := exec.Command("git", "-C", root, "merge-tree", "--write-tree", "--name-only", "-z", "--no-messages", ours, theirs)
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil {
		return strings.TrimRight(string(out), "\x00\n"), nil, nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return "", nil, fmt.Errorf("local merge unavailable: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	fields := bytes.Split(out, []byte{0})
	paths := []string{}
	for _, field := range fields[1:] {
		if len(field) == 0 {
			break
		}
		paths = append(paths, string(field))
	}
	if len(paths) == 0 {
		return "", nil, fmt.Errorf("local merge unavailable: git reported no conflicting paths")
	}
	slices.Sort(paths)
	e := &Evidence{Cause: "default-conflict", DefaultRef: source.Ref, DefaultCommit: source.Commit, HandoffID: handoff, Head: head, ConflictingPaths: paths}
	for _, path := range paths {
		if strings.ToValidUTF8(path, "�") != path {
			e.PathBytes = policy.PathBytes(paths)
			break
		}
	}
	return "", e, nil
}

// UpdateLimit describes the current trusted cap plus person allowances.
type UpdateLimit struct {
	Count int64 `json:"count"`
	Cap   int64 `json:"cap"`
}

func (limit UpdateLimit) Reached() bool { return limit.Count >= limit.Cap }
