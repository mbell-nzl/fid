package project

import (
	"fmt"
	"path/filepath"
	"strings"
)

type repositoryRefs struct {
	root, gitDir, head, tree string
}

func readRepositoryRefs(root string) (repositoryRefs, error) {
	directory, err := filepath.Abs(root)
	if err != nil {
		return repositoryRefs{}, fmt.Errorf("resolve repository root: %w", err)
	}
	lines := discoveryGitReader(gitOutput).revParseLines(directory, nil, 4, "--show-toplevel", "--git-dir", "HEAD", "HEAD^{tree}")
	// If Git locates another directory, ask the remaining questions from that
	// directory. Relative Git environment paths can resolve differently there.
	if lines != nil && lines[0] == directory && !strings.HasSuffix(directory, "\r") &&
		gitObjectID(lines[2]) && gitObjectID(lines[3]) {
		return repositoryRefs{directory, strings.TrimSuffix(lines[1], "\r"), lines[2], lines[3]}, nil
	}
	root, err = gitText(directory, "rev-parse", "--show-toplevel")
	if err != nil {
		return repositoryRefs{}, unsafeRepositoryReason("not-a-repository", "repository root: %v", err)
	}
	head, err := gitText(root, "rev-parse", "HEAD")
	if err != nil {
		return repositoryRefs{}, unsafeRepositoryReason("not-a-repository", "missing base: %v", err)
	}
	tree, err := gitText(root, "rev-parse", "HEAD^{tree}")
	if err != nil {
		return repositoryRefs{}, unsafeRepositoryReason("not-a-repository", "missing tree: %v", err)
	}
	return repositoryRefs{root: root, head: head, tree: tree}, nil
}

func gitObjectID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for _, digit := range value {
		if (digit < '0' || digit > '9') && (digit < 'a' || digit > 'f') {
			return false
		}
	}
	return true
}
