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
)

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
	if err := compactTestLog(log.Value.String(), root); err != nil {
		fmt.Fprintf(os.Stderr, "leaving Go test log intact: %v\n", err)
	}
}

func compactTestLog(path, root string) error {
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
	paths := testLogPaths{root: root, resolvedRoot: resolvedRoot, outside: make(map[string]bool)}
	writer := bufio.NewWriter(temp)
	if err := filterTestLog(bufio.NewReader(source), writer, &paths); err != nil {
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
// chdir, uses it to resolve relative names, and ignores absolute open/stat
// paths outside the package's module root. Preserve all other inputs.
func filterTestLog(reader *bufio.Reader, writer *bufio.Writer, paths *testLogPaths) error {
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

type testLogPaths struct {
	root, resolvedRoot string
	outside            map[string]bool
}

func (p *testLogPaths) ignored(name string) bool {
	if outside, ok := p.outside[name]; ok {
		return outside
	}
	outside := p.isOutside(name)
	p.outside[name] = outside
	return outside
}

func (p *testLogPaths) isOutside(name string) bool {
	// Go checks both the original and symlink-resolved paths against the
	// module root and its resolved form (search.InDir). Keep non-canonical
	// spellings too, because cleaning them can erase a lexical match.
	if filepath.Clean(name) != name || withinModule(name, p.root) || withinModule(name, p.resolvedRoot) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(name)
	if err == nil {
		return !withinModule(resolved, p.root) && !withinModule(resolved, p.resolvedRoot)
	}
	if !os.IsNotExist(err) {
		return false
	}
	// A missing input may be reached through an alias of the module. Keep
	// it if the alias (including a dangling symlink) could lead into it.
	if _, err := os.Lstat(name); !os.IsNotExist(err) {
		return false
	}
	parent := filepath.Dir(name)
	return parent != name && p.ignored(parent)
}

func withinModule(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
