package project

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// localStateBeforeBatching preserves the separate reads and hash order of
// LocalState at c95af966. Keep digest assembly independent of LocalState so
// a change affecting both batched and fallback reads fails the comparison.
func localStateBeforeBatching(root string, commits ...string) (string, error) {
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
	operation, err := operationMarker(root, "")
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
				state, err = localStateBeforeBatching(filename)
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
