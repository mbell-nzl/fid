package gittest

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// MkdirTemp creates a disposable test directory with the usual os.MkdirTemp
// semantics. Its caller still owns cleanup.
func MkdirTemp(dir, pattern string) (string, error) {
	path, err := os.MkdirTemp(dir, pattern)
	if err == nil {
		rememberDisposableDir(path)
	}
	return path, err
}

// TempDir creates a directory that testing will remove at test cleanup.
func TempDir(t testing.TB) string {
	t.Helper()
	path := t.TempDir()
	rememberDisposableDir(path)
	return path
}

var disposableDirs = struct {
	sync.Mutex
	names []string
}{}

func rememberDisposableDir(path string) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return
	}
	disposableDirs.Lock()
	defer disposableDirs.Unlock()
	disposableDirs.names = append(disposableDirs.names, absolute, resolved)
}

// CompactTestLog runs after m.Run has closed Go's input log and the suite has
// cleaned up its fixtures. Go will read this file before saving a test result.
// Any failure leaves Go's original log available for normal cache processing.
func CompactTestLog() {
	log := flag.Lookup("test.testlogfile")
	if log == nil || !flag.Parsed() || !filepath.IsAbs(log.Value.String()) {
		return
	}
	root := ModuleRoot()
	cwd, err := os.Getwd()
	if err != nil || !filepath.IsAbs(root) || !withinModule(cwd, root) {
		return
	}
	disposableDirs.Lock()
	defer disposableDirs.Unlock()
	if err := compactTestLog(log.Value.String(), root, disposableDirs.names...); err != nil {
		fmt.Fprintf(os.Stderr, "leaving Go test log intact: %v\n", err)
	}
}

func compactTestLog(path, root string, disposable ...string) error {
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("resolve module root: %w", err)
	}
	source, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open test log: %w", err)
	}
	defer func() { _ = source.Close() }()

	// Only replace the file after the entire format has been recognised and
	// the shortened log written successfully. No in-place truncation.
	temp, err := os.CreateTemp(filepath.Dir(path), "fid-testlog-*")
	if err != nil {
		return fmt.Errorf("create compacted test log: %w", err)
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	defer func() { _ = temp.Close() }()
	paths := removedDisposableDirs(root, resolvedRoot, disposable)
	writer := bufio.NewWriter(temp)
	if err := filterTestLog(bufio.NewReader(source), writer, paths); err != nil {
		return err
	}
	if err := writer.Flush(); err != nil {
		return fmt.Errorf("flush compacted test log: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close compacted test log: %w", err)
	}
	if err := source.Close(); err != nil {
		return fmt.Errorf("close original test log: %w", err)
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return fmt.Errorf("replace test log: %w", err)
	}
	return nil
}

// The header and operations come from Go's testing/internal/testdeps/deps.go
// and cmd/go/internal/test/test.go (computeTestInputsID). Go hashes every
// chdir and uses it to resolve relative names. Go can start counting a
// previously ignored external path if it later links into the module, so
// only discard absolute paths in known, removed disposable directories.
func filterTestLog(reader *bufio.Reader, writer *bufio.Writer, paths testLogPaths) error {
	header, err := reader.ReadString('\n')
	if err != nil || header != "# test log\n" {
		return fmt.Errorf("unrecognised Go test log header")
	}
	if _, err := writer.WriteString(header); err != nil {
		return fmt.Errorf("write test log header: %w", err)
	}
	type entry struct{ cwd, line string }
	seen := make(map[entry]struct{})
	var cwd string
	for {
		line, err := reader.ReadString('\n')
		if errors.Is(err, io.EOF) && line == "" {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read complete test log line: %w", err)
		}
		op, name, ok := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		if !ok || name == "" {
			return fmt.Errorf("unrecognised Go test log entry %q", line)
		}
		key := entry{line: line}
		switch op {
		case "chdir":
			if !filepath.IsAbs(name) {
				return fmt.Errorf("relative directory in Go test log: %q", name)
			}
			cwd = name
		case "getenv":
		case "open", "stat":
			if !filepath.IsAbs(name) {
				key.cwd = cwd
			}
		default:
			return fmt.Errorf("unrecognised Go test log operation %q", op)
		}
		if op != "chdir" {
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			if op != "getenv" && filepath.IsAbs(name) && paths.ignored(name) {
				continue
			}
		}
		if _, err := writer.WriteString(line); err != nil {
			return fmt.Errorf("write compacted test log: %w", err)
		}
	}
}

// The map starts with the disposable roots eligible for omission and caches
// ancestry lookups as the log is read.
type testLogPaths map[string]bool

func removedDisposableDirs(root, resolvedRoot string, disposable []string) testLogPaths {
	paths := make(testLogPaths)
	for _, dir := range disposable {
		if _, seen := paths[dir]; seen {
			continue
		}
		_, err := os.Lstat(dir)
		if os.IsNotExist(err) && outsideModule(dir, root, resolvedRoot) {
			paths[dir] = true
		}
	}
	return paths
}

func (p testLogPaths) ignored(name string) bool {
	if filepath.Clean(name) != name {
		return false
	}
	if ignored, ok := p[name]; ok {
		return ignored
	}
	parent := filepath.Dir(name)
	ignored := parent != name && p.ignored(parent)
	p[name] = ignored
	return ignored
}

func outsideModule(name, root, resolvedRoot string) bool {
	// Check the nearest existing ancestor too: a removed directory can
	// still be named through a symlink into the module.
	for {
		if !filepath.IsAbs(name) || filepath.Clean(name) != name ||
			withinModule(name, root) || withinModule(name, resolvedRoot) {
			return false
		}
		resolved, err := filepath.EvalSymlinks(name)
		if err == nil {
			return !withinModule(resolved, root) && !withinModule(resolved, resolvedRoot)
		}
		if !os.IsNotExist(err) {
			return false
		}
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			return false
		}
		parent := filepath.Dir(name)
		if parent == name {
			return false
		}
		name = parent
	}
}

func withinModule(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
