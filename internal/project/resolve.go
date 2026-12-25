// Package project resolves fid project roots through git.
package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mbell-nzl/fid/internal/config"
)

var ErrNotFound = errors.New("project not found")

// ErrNotARepository marks a discovery refusal: git found no worktree at or
// above the start directory. The error also carries a
// RepositoryUnavailableError with reason not-a-repository.
var ErrNotARepository = errors.New("not a git repository")

// ErrUnsafeLedger marks a discovery refusal: git and LedgerDir name different
// ledgers, or git could track the ledger. The error also carries a
// RepositoryUnavailableError with reason unsafe-path.
var ErrUnsafeLedger = errors.New("unsafe ledger location")

// Resolve returns the fid project root for start: the top level of its git
// worktree, which must directly contain the ledger.
func Resolve(start string) (string, error) {
	root, err := Discover(start)
	if err != nil {
		return "", err
	}
	if !isProjectRoot(root) {
		return "", fmt.Errorf("%w: %s", ErrNotFound, root)
	}
	return root, nil
}

// Discover returns the top level of the git worktree containing start, as
// git reports it, so symlinks are resolved. Discovery starts at start, as
// `git -C start` would.
//
// Discovery reads the top level and common directory together when Git returns
// exactly two lines, and separately when either path might contain a newline.
// With a relative GIT_DIR, discovery first reads the hook's original worktree.
// Discover refuses with ErrUnsafeLedger where fid could write outside <common>/fid or
// where git could track the ledger: where LedgerDir names a different ledger
// from git's, or where the common directory is inside the worktree but not
// within a .git directory, or the worktree is inside the ledger. Once the
// location is verified, it checks build acceptance before inspecting the
// ledger itself.
func Discover(start string) (string, error) {
	root, err := discoverLedgerLocation(start, false)
	if err != nil {
		return "", err
	}
	if err := config.CheckLedgerAccess(os.Getenv, config.LedgerDir(root)); err != nil {
		return "", err
	}
	return root, nil
}

// DiscoverForInstallation verifies a repository's ledger location without
// opening the ledger or applying its current build acceptance. Only the
// installation command needs to discover protected locations before acceptance.
// The explicitly selected path owns discovery, even inside a Git hook.
func DiscoverForInstallation(start string) (string, error) {
	return discoverLedgerLocation(start, true)
}

type discoveryGitReader func(string, ...string) ([]byte, error)

func discoverLedgerLocation(start string, installing bool) (string, error) {
	directory, err := absoluteDirectory(start)
	if err != nil {
		return "", err
	}
	read := gitOutput
	var options []string
	if installing {
		read = installationGitOutput
	} else {
		options, err = discoveryGitOptions()
		if err != nil {
			return "", notARepository(directory, err)
		}
	}
	root, common, err := discoveryPaths(directory, options, read)
	if err != nil {
		return "", err
	}
	if installing && !within(root, directory) {
		return "", unsafeLedger("the protected path %s is outside the discovered worktree %s", directory, root)
	}
	if err := checkLedgerLocation(root, common); err != nil {
		return "", err
	}
	return root, nil
}

// Repository selectors and command-line config inherited from Git can pin
// discovery to the installer's own repository. Drop them for installation
// only, preserving normal hook discovery for all other fid commands.
func installationGitOutput(directory string, arguments ...string) ([]byte, error) {
	var environment []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_IMPLICIT_WORK_TREE",
			"GIT_CONFIG", "GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS":
			continue
		}
		environment = append(environment, entry)
	}
	return gitOutputWithEnvironment(directory, environment, arguments...)
}

func discoveryPaths(directory string, options []string, read discoveryGitReader) (string, string, error) {
	lines := read.revParseLines(directory, options, 2, "--show-toplevel", "--path-format=absolute", "--git-common-dir")
	if lines != nil && filepath.IsAbs(lines[0]) && filepath.IsAbs(lines[1]) {
		return lines[0], lines[1], nil
	}
	root, err := read.gitPath(directory, options, "--show-toplevel")
	if err != nil {
		return "", "", notARepository(directory, err)
	}
	common, err := read.gitPath(directory, options, "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", "", notARepository(directory, err)
	}
	if strings.HasPrefix(common, "--path-format=absolute\n") || common == "--path-format=absolute" {
		version, err := read(directory, "--version")
		if err != nil {
			return "", "", unsafeLedger("git does not support --path-format=absolute; fid needs git 2.31 or later (read git version: %v)", err)
		}
		return "", "", unsafeLedger("%s does not support --path-format=absolute; fid needs git 2.31 or later", strings.TrimSpace(string(version)))
	}
	return root, common, nil
}

// gitPath returns the one path `git rev-parse` reports for arguments. Git
// ends its output with a newline, and a path may end in one too, so exactly
// one is stripped.
func (read discoveryGitReader) gitPath(directory string, options []string, arguments ...string) (string, error) {
	output, err := read.revParse(directory, options, arguments...)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(output), "\n"), nil
}

func (read discoveryGitReader) revParse(directory string, options []string, arguments ...string) ([]byte, error) {
	args := append(append([]string(nil), options...), "rev-parse")
	return read(directory, append(args, arguments...)...)
}

// A path can include a line feed. Require exactly one terminated, nonempty
// line per question, or let the caller ask the original questions separately.
func (read discoveryGitReader) revParseLines(directory string, options []string, count int, arguments ...string) []string {
	out, err := read.revParse(directory, options, arguments...)
	if err != nil || len(out) == 0 || out[len(out)-1] != '\n' {
		return nil
	}
	lines := strings.Split(string(out[:len(out)-1]), "\n")
	if len(lines) != count {
		return nil
	}
	for _, line := range lines {
		if line == "" || strings.ContainsRune(line, 0) {
			return nil
		}
	}
	return lines
}

// A hook's relative GIT_DIR belongs to its original working directory.
// Preserve both the repository and git's inferred worktree before -C moves
// into --project; an explicit git directory otherwise makes git infer that
// subdirectory as the worktree. Options leave the process environment alone.
func discoveryGitOptions() ([]string, error) {
	gitDir := os.Getenv("GIT_DIR")
	if gitDir == "" || filepath.IsAbs(gitDir) {
		return nil, nil
	}
	abs, err := filepath.Abs(gitDir)
	if err != nil {
		return nil, fmt.Errorf("resolve GIT_DIR: %w", err)
	}
	root, err := discoveryGitReader(gitOutput).gitPath(".", nil, "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("resolve hook worktree: %w", err)
	}
	return []string{"--git-dir=" + abs, "--work-tree=" + root}, nil
}

func notARepository(directory string, err error) error {
	return fmt.Errorf("%w: %w", ErrNotARepository, unsafeRepositoryReason("not-a-repository", "%s is not in a git repository (%v)", directory, err))
}

// checkLedgerLocation refuses unless git and LedgerDir name the same ledger
// for the worktree root, and git can't track it. Both sides are compared
// with the common directory resolved: a .git that is itself a symlink is
// no disagreement. The ledger directory itself is still checked separately.
func checkLedgerLocation(root, common string) error {
	resolvedGitLedger, agree := agreedLedger(root, common)
	if !agree {
		return unsafeLedger("git and the worktree name different ledgers: git names %s, but the worktree %s names %s; check GIT_DIR, GIT_COMMON_DIR, GIT_WORK_TREE and core.worktree", filepath.Join(common, config.LedgerDirName), root, config.LedgerDir(root))
	}
	resolvedRoot := root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		resolvedRoot = resolved
	}
	resolvedCommon := filepath.Dir(resolvedGitLedger)
	if within(resolvedGitLedger, resolvedRoot) {
		return unsafeLedger("the worktree %s is inside the ledger %s", resolvedRoot, resolvedGitLedger)
	}
	if !within(resolvedRoot, resolvedCommon) {
		return nil
	}
	relative, _ := filepath.Rel(resolvedRoot, resolvedCommon) // within checked it
	for _, segment := range strings.Split(relative, string(filepath.Separator)) {
		if segment == ".git" {
			return nil
		}
	}
	return unsafeLedger("git could track the ledger %s: the git common directory %s is inside the worktree %s, outside any .git directory", resolvedGitLedger, resolvedCommon, root)
}

// agreedLedger returns the ledger that git, naming common for the worktree
// root, and LedgerDir both name, with symlinks resolved. It reports false
// where they name different ledgers.
func agreedLedger(root, common string) (string, bool) {
	gitLedger, gitErr := resolveParent(filepath.Join(common, config.LedgerDirName))
	ledger, err := resolveParent(config.LedgerDir(root))
	return gitLedger, gitErr == nil && err == nil && ledger == gitLedger
}

// within reports whether path is base or below it. Both are compared as
// given, so the caller resolves symlinks in both or in neither.
func within(base, path string) bool {
	relative, err := filepath.Rel(base, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// resolveParent resolves symlinks in path's parent, which must exist; path
// itself need not.
func resolveParent(path string) (string, error) {
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

func unsafeLedger(format string, arguments ...any) error {
	return fmt.Errorf("%w: %w", ErrUnsafeLedger, unsafeRepositoryReason("unsafe-path", format, arguments...))
}

func absoluteDirectory(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve project path %q: %w", path, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("inspect project path %q: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("inspect project path %q: not a directory", abs)
	}
	return filepath.Clean(abs), nil
}

func isProjectRoot(root string) bool {
	info, err := os.Lstat(config.LedgerDir(root))
	return err == nil && info.IsDir() && info.Mode()&fs.ModeSymlink == 0
}
