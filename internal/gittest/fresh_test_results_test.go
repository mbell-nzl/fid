//go:build testfreshness

package gittest_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

const freshnessMarker = "freshness probe reached the changed child input"

// Use the real Go tests and their declarations in a disposable module. On a
// cache miss, each edited input makes the child fail with a distinctive message.
func TestFreshTestResults(t *testing.T) {
	t.Parallel()
	root := freshnessWorkspace(t)
	// Keep the real shell entry point and Go test, but make the child quick
	// enough to probe individual loop inputs without rerunning the full suite.
	writeFreshnessInput(t, filepath.Join(root, "loops/selftest.py"), []byte(`from pathlib import Path

inputs = [*Path('.').glob('*.py'), Path('../docs/specs/LOOP_CONTRACT.md'), Path('../.github/workflows/ci.yml')]
marker = 'freshness probe' + ' reached the changed child input'
for path in inputs:
    if marker in path.read_text():
        raise SystemExit(marker)
`))
	quotedMarker := strconv.Quote(freshnessMarker)
	exit := "\nfunc init() { println(" + quotedMarker + "); os.Exit(86) }\n"
	for _, tc := range []struct {
		test, pkg string
		edits     []freshnessEdit
	}{
		{"TestV9LoopSelftest", "loops", []freshnessEdit{
			{path: "loops/loop.py", suffix: "\n# " + freshnessMarker + "\n"},
			{path: "docs/specs/LOOP_CONTRACT.md", suffix: "\n" + freshnessMarker + "\n"},
			{path: ".github/workflows/ci.yml", suffix: "\n# " + freshnessMarker + "\n"},
			{path: "loops/fid_freshness_probe.py", suffix: "# " + freshnessMarker + "\n"},
		}},
		{"TestNamedCheckRunnerRequiresEveryNamedTestToRunAndPass", "cmd/fid", []freshnessEdit{
			{path: ".github/scripts/named_test.py", prefix: "raise SystemExit(" + quotedMarker + ")\n"},
		}},
		{"TestCheckResultFieldDigestGuardAndMalformedInsertFailClosedThroughCLI", "internal/export", []freshnessEdit{
			{path: "cmd/fid/main.go", suffix: exit},
			{path: "cmd/fid/fid_freshness_probe.go", suffix: "package main\n\nimport \"os\"\n" + exit},
		}},
	} {
		t.Run(tc.pkg, func(t *testing.T) { //nolint:paralleltest // The probes edit inputs in one shared scratch module.
			probe := freshnessProbe(t, root, tc.pkg, tc.test)
			cached := "ok  \tgithub.com/mbell-nzl/fid/" + tc.pkg + "\t(cached)\n"
			if out, err := probe("first"); err != nil || strings.Contains(out, cached) || !strings.Contains(out, "--- PASS: "+tc.test+" (") {
				t.Fatalf("prime passing result: %v\n%s", err, out)
			}
			if out, err := probe("second"); err != nil || !strings.Contains(out, cached) {
				t.Fatalf("unchanged inputs should reuse the passing result across sessions: %v\n%s", err, out)
			}
			for _, edit := range tc.edits {
				t.Run(edit.path, func(t *testing.T) { //nolint:paralleltest // Restore each edit before probing the next input.
					edit.apply(t, root)
					if out, err := probe("second"); err == nil || !strings.Contains(out, freshnessMarker) {
						t.Fatalf("changing %s should rerun %s and reach the changed child input: %v\n%s", edit.path, tc.test, err, out)
					}
				})
			}
		})
	}
}

func freshnessWorkspace(t *testing.T) string {
	t.Helper()
	root := gittest.NewWorkspace(t)
	source := filepath.Join("..", "..")
	for _, dir := range []string{"cmd", "internal", "loops", "migrations", ".github/scripts"} {
		if err := os.CopyFS(filepath.Join(root, dir), os.DirFS(filepath.Join(source, dir))); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "go.sum", "docs/specs/LOOP_CONTRACT.md", ".github/workflows/ci.yml"} {
		contents, err := os.ReadFile(filepath.Join(source, name))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFreshnessInput(t, path, contents)
	}
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Name() == ".git" && entry.IsDir() {
			return filepath.SkipDir
		}
		if entry.Type().IsRegular() {
			return ageFreshnessInput(path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return root
}

func freshnessProbe(t *testing.T, root, pkg, test string) func(string) (string, error) {
	t.Helper()
	scratch := t.TempDir()
	codex := filepath.Join(scratch, "codex")
	return func(session string) (string, error) {
		shim := filepath.Join(codex, "tmp", "arg0-linux", "codex-arg0"+session)
		if err := os.MkdirAll(shim, 0o700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "python3", filepath.Join(root, ".github/scripts/ci_tests.py"), "test")
		cmd.Dir = filepath.Join(root, pkg)
		cmd.Env = append(cmd.Environ(), "CODEX_HOME="+codex, "PATH="+shim+string(os.PathListSeparator)+os.Getenv("PATH"),
			"XDG_CONFIG_HOME="+filepath.Join(scratch, "config"), "PYTHONDONTWRITEBYTECODE=1", "GOFLAGS=-v -run=^"+test+"$",
			"GOENV=off", "GOWORK=off", "GODEBUG=")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
}

type freshnessEdit struct {
	path, prefix, suffix string
}

func (edit freshnessEdit) apply(t *testing.T, root string) {
	t.Helper()
	path := filepath.Join(root, edit.path)
	original, err := os.ReadFile(path)
	switch {
	case err == nil:
		t.Cleanup(func() { writeFreshnessInput(t, path, original) })
	case os.IsNotExist(err):
		t.Cleanup(func() {
			if err := os.Remove(path); err != nil {
				t.Error(err)
			}
		})
	default:
		t.Fatal(err)
	}
	writeFreshnessInput(t, path, []byte(edit.prefix+string(original)+edit.suffix))
}

func writeFreshnessInput(t *testing.T, path string, contents []byte) {
	t.Helper()
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ageFreshnessInput(path); err != nil {
		t.Fatal(err)
	}
}

func ageFreshnessInput(path string) error {
	// Go won't cache a test that opened a file modified in the last two seconds.
	past := time.Unix(100, 0)
	return os.Chtimes(path, past, past)
}
