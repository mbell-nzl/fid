package project

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/lockguard"
)

// Preview keeps helper-backed Git observations outside the journal lock. Its
// validation reads only raw files, index entries, refs, config and attributes;
// none of those plumbing commands can run a clean filter or merge driver.
type Preview struct {
	observation Observation
	state       string
}

func PrepareObservation(root string, headOnly bool) (Preview, error) {
	if err := lockguard.Check("Git worktree observation"); err != nil {
		return Preview{}, err
	}
	// Retry the whole preview, including the raw state binding, with one
	// shared budget. Retrying only the pair could leave a stale raw state.
	return retryCapture(func() (Preview, error) { return prepareObservation(root, headOnly) })
}

func prepareObservation(root string, headOnly bool) (Preview, error) {
	before, err := LocalState(root)
	if err != nil {
		return Preview{}, err
	}
	observe := observeRepository
	if headOnly {
		observe = observeHead
	}
	observation, observedErr := capturePair(func() (Observation, error) { return observe(root) })
	p := Preview{observation: observation, state: before}
	if _, err := p.Recheck(root); err != nil {
		return Preview{}, err
	}
	return p, observedErr
}

func (p Preview) Recheck(root string) (Observation, error) {
	state, err := LocalState(root)
	if err != nil {
		return Observation{}, err
	}
	if state != p.state {
		return Observation{}, unsafeRepository("repository evidence changed; retry")
	}
	return p.observation, nil
}

// LocalState hashes inputs without running helper-capable Git commands. Extra
// commits supply paths whose attributes matter to a pending merge, even when
// absent from this checkout. Object IDs bind committed contents. Raw worktree
// bytes also catch edits that a configured clean filter would normalize away.
// Replacement mappings bind Git's effective objects even when HEAD and the
// committed path set stay the same; Git's listing honors GIT_REPLACE_REF_BASE.
func LocalState(root string, commits ...string) (string, error) {
	hash := sha256.New()
	add := func(value []byte) { _, _ = fmt.Fprintf(hash, "%d:", len(value)); _, _ = hash.Write(value) }
	head, gitDir, err := localHeadAndGitDir(root)
	if err != nil {
		return "", err
	}
	add(head)
	replacements, err := gitOutput(root, "replace", "--list", "--format=medium")
	if err != nil {
		return "", unsafeRepository("read local repository inputs: %v", err)
	}
	add(replacements)
	index, paths := localIndexAndPaths(root)
	if paths == nil {
		index, err = gitOutput(root, "ls-files", "--stage", "-v", "-z")
		if err != nil {
			return "", unsafeRepository("read local repository inputs: %v", err)
		}
	}
	add(index)
	cfg, err := gitOutput(root, "config", "--null", "--list", "--includes")
	if err != nil {
		return "", unsafeRepository("read local repository inputs: %v", err)
	}
	add(cfg)
	operation, err := operationMarker(root, gitDir)
	if err != nil {
		return "", err
	}
	add([]byte(operation))
	if paths == nil {
		raw, err := gitOutput(root, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
		if err != nil {
			return "", unsafeRepository("list local repository inputs: %v", err)
		}
		paths = nulPaths(raw)
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	for _, path := range paths {
		add([]byte(path))
		filename := filepath.Join(root, path)
		info, err := os.Lstat(filename)
		if err == nil && info.IsDir() {
			// A tracked directory is a gitlink. An uninitialized submodule
			// has no checkout to change; initialized ones need their own inputs.
			state := "uninitialized submodule"
			if _, err := os.Stat(filepath.Join(filename, ".git")); err == nil {
				state, err = LocalState(filename)
				if err != nil {
					return "", err
				}
			}
			add([]byte(state))
			continue
		}
		image, err := worktreeImage(root, path)
		if err != nil {
			return "", err
		}
		add([]byte(fmt.Sprint(image)))
	}
	for _, commit := range append([]string{"HEAD"}, commits...) {
		out, err := gitOutput(root, "ls-tree", "-r", "--name-only", "-z", commit)
		if err != nil {
			return "", unsafeRepository("list committed repository inputs: %v", err)
		}
		paths = append(paths, nulPaths(out)...)
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	attrs, err := localAttributes(root, paths)
	if err != nil {
		return "", err
	}
	add(attrs)
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func localHeadAndGitDir(root string) ([]byte, string, error) {
	lines := discoveryGitReader(gitOutput).revParseLines(root, nil, 2, "--git-dir", "HEAD")
	if lines != nil && gitObjectID(lines[1]) {
		return []byte(lines[1] + "\n"), strings.TrimSuffix(lines[0], "\r"), nil
	}
	head, err := gitOutput(root, "rev-parse", "HEAD")
	if err != nil {
		return nil, "", unsafeRepository("read local repository inputs: %v", err)
	}
	return head, "", nil
}

// The NUL framing protects arbitrary path bytes. Only cached entries have
// stage metadata, and -v prefixes untracked entries with '? '. A nil path
// list requests the separate reads on any unsupported output or size limit.
func localIndexAndPaths(root string) ([]byte, []string) {
	raw, err := gitOutput(root, "ls-files", "--stage", "-v", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, nil
	}
	paths := make([]string, 0)
	var index []byte
	for len(raw) > 0 {
		record, rest, terminated := bytes.Cut(raw, []byte{0})
		if !terminated || len(record) < 3 || record[1] != ' ' {
			return nil, nil
		}
		switch record[0] {
		case '?':
			paths = append(paths, string(record[2:]))
		case 'H', 'h', 'S', 's', 'M', 'm':
			metadata, path, ok := bytes.Cut(record[2:], []byte{'\t'})
			if !ok || len(path) == 0 || !validIndexMetadata(metadata) {
				return nil, nil
			}
			paths = append(paths, string(path))
			index = append(index, raw[:len(record)+1]...)
		default:
			return nil, nil
		}
		raw = rest
	}
	return index, paths
}

func validIndexMetadata(metadata []byte) bool {
	mode, rest, _ := bytes.Cut(metadata, []byte{' '})
	oid, stage, _ := bytes.Cut(rest, []byte{' '})
	return len(mode) == 6 && gitObjectID(string(oid)) && len(stage) == 1 && stage[0] >= '0' && stage[0] <= '3'
}

func nulPaths(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
}

func localAttributes(root string, paths []string) ([]byte, error) {
	command := exec.Command("git", "-C", root, "-c", "core.fsmonitor=false", "check-attr", "--all", "-z", "--stdin")
	command.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0")
	command.Stdin = bytes.NewBufferString(strings.Join(paths, "\x00") + "\x00")
	if len(paths) == 0 {
		command.Stdin = nil
	}
	out, err := command.Output()
	if err != nil {
		return nil, unsafeRepository("read local attributes: %v", err)
	}
	return out, checkRepositoryOutputSize(len(out))
}
