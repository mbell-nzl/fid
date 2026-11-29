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
)

// Preview keeps helper-backed Git observations outside the journal lock. Its
// validation reads only raw files, index entries, refs, config and attributes;
// none of those plumbing commands can run a clean filter or merge driver.
type Preview struct {
	observation Observation
	state       string
}

func PrepareObservation(root string, headOnly bool) (Preview, error) {
	before, err := LocalState(root)
	if err != nil {
		return Preview{}, err
	}
	observe := ObserveRepository
	if headOnly {
		observe = ObserveHead
	}
	observation, observedErr := observe(root)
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
	for _, args := range [][]string{
		{"rev-parse", "HEAD"},
		{"replace", "--list", "--format=medium"},
		{"ls-files", "--stage", "-v", "-z"},
		{"config", "--null", "--list", "--includes"},
	} {
		out, err := gitOutput(root, args...)
		if err != nil {
			return "", unsafeRepository("read local repository inputs: %v", err)
		}
		add(out)
	}
	operation, err := operationMarker(root)
	if err != nil {
		return "", err
	}
	add([]byte(operation))
	raw, err := gitOutput(root, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", unsafeRepository("list local repository inputs: %v", err)
	}
	paths := nulPaths(raw)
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
