//go:build testfreshness

package gittest_test

import (
	"cmp"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

const freshnessMarker = "freshness probe reached the changed child input"

const (
	freshnessEmbeddedRoot   = "internal/show/fid_freshness_probe.txt"
	freshnessEmbeddedNested = "internal/show/testdata/freshness/message.txt"
	freshnessEmbeddedMarker = "freshness probe reached the changed embedded CLI input"
)

// Use the real Go tests and their declarations in a disposable module. On a
// cache miss, each edited input makes the child fail with a distinctive message.
func TestFreshTestResults(t *testing.T) {
	t.Parallel()
	root := freshnessWorkspace(t)
	if err := os.Mkdir(filepath.Join(root, ".cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Keep the real shell entry point and Go test, but make the child quick
	// enough to probe individual loop inputs without rerunning the full suite.
	writeFreshnessInput(t, filepath.Join(root, "loops/selftest.py"), []byte(`from pathlib import Path

inputs = [
    *Path('.').glob('*.py'),
    Path('prompts/reviewer.md'),
    Path('../docs/specs/LOOP_CONTRACT.md'),
    Path('../.github/workflows/ci.yml'),
]
marker = 'freshness probe' + ' reached the changed child input'
for path in inputs:
    if marker in path.read_text():
        raise SystemExit(marker)
`))
	quotedMarker := strconv.Quote(freshnessMarker)
	// The built-in panic makes the child fail without relying on the edited file's imports.
	goProbe := "\nfunc init() { panic(" + quotedMarker + ") }\n"
	writeFreshnessEmbeds(t, root)
	t.Run("unrelated-files", func(t *testing.T) { //nolint:paralleltest // The probes edit inputs in one shared scratch module.
		probeUnrelatedTests(t, root)
	})
	for _, tc := range []struct {
		test, pkg string
		edits     []freshnessEdit
	}{
		{"TestV9LoopSelftest", "loops", []freshnessEdit{
			{path: "loops/selftest.sh", prefix: "printf '%s\\n' '" + freshnessMarker + "' >&2\nexit 86\n"},
			{path: "loops/loop.py", suffix: "\n# " + freshnessMarker + "\n"},
			{path: "loops/prompts/reviewer.md", suffix: "\n" + freshnessMarker + "\n"},
			{path: "docs/specs/LOOP_CONTRACT.md", suffix: "\n" + freshnessMarker + "\n"},
			{path: ".github/workflows/ci.yml", suffix: "\n# " + freshnessMarker + "\n"},
			{path: "loops/fid_freshness_probe.py", suffix: "# " + freshnessMarker + "\n"},
		}},
		{"TestNamedCheckRunnerRequiresEveryNamedTestToRunAndPass", "cmd/fid", []freshnessEdit{
			{path: ".github/scripts/named_test.py", prefix: "raise SystemExit(" + quotedMarker + ")\n"},
		}},
		{"TestCheckResultFieldDigestGuardAndMalformedInsertFailClosedThroughCLI", "internal/export", []freshnessEdit{
			{path: "cmd/fid/main.go", suffix: goProbe},
			// The show package is in the child CLI's import graph only.
			{path: "internal/show/recipe.go", suffix: goProbe},
			{path: freshnessEmbeddedRoot, suffix: "changed\n", want: freshnessEmbeddedMarker},
			{path: freshnessEmbeddedNested, suffix: "changed\n", want: freshnessEmbeddedMarker},
			// Cobra is used by the child CLI build and absent from the export test's dependencies.
			{
				path:   "go.mod",
				suffix: "\nreplace github.com/spf13/cobra => ./missing-freshness-cobra\n",
				want:   "replacement directory ./missing-freshness-cobra does not exist",
			},
			{
				path:    "go.sum",
				rewrite: withoutCobraModuleChecksum,
				want:    "missing go.sum entry for module providing package github.com/spf13/cobra",
			},
			// Adding then removing a file changes the directory's mtime, so probe additions last.
			{path: "cmd/fid/fid_freshness_probe.go", suffix: "package main\n" + goProbe},
		}},
	} {
		t.Run(tc.pkg, func(t *testing.T) { //nolint:paralleltest // The probes edit inputs in one shared scratch module.
			probe := freshnessProbe(t, root, tc.pkg, tc.test)
			cached := "ok  \tgithub.com/mbell-nzl/fid/" + tc.pkg + "\t(cached)\n"
			start := time.Now()
			out, err := probe("first")
			if err != nil || strings.Contains(out, cached) || !strings.Contains(out, "--- PASS: "+tc.test+" (") {
				t.Fatalf("prime passing result: %v\n%s", err, out)
			}
			if tc.pkg == "internal/export" {
				t.Logf("primed %s in %s", tc.test, time.Since(start).Round(time.Millisecond))
				t.Run("unrelated-files", func(t *testing.T) { //nolint:paralleltest // Restore unrelated files before testing real edits.
					probeUnrelatedFiles(t, root, probe, cached)
				})
			}
			for _, edit := range tc.edits {
				t.Run(edit.path, func(t *testing.T) { //nolint:paralleltest // Restore each edit before probing the next input.
					if out, err := probe("second"); err != nil || !strings.Contains(out, cached) {
						t.Fatalf("unchanged inputs should reuse the passing result before changing %s: %v\n%s", edit.path, err, out)
					}
					edit.apply(t, root)
					want := cmp.Or(edit.want, freshnessMarker)
					out, err := probe("second")
					if err == nil || !strings.Contains(out, "--- FAIL: "+tc.test+" (") || !strings.Contains(out, want) {
						t.Fatalf("changing %s should rerun %s and fail with %q: %v\n%s", edit.path, tc.test, want, err, out)
					}
				})
			}
		})
	}
	t.Run("optional-build-inputs", func(t *testing.T) { //nolint:paralleltest // The probe creates a nested scratch module.
		probeOptionalBuildInputs(t, root)
	})
}

func probeUnrelatedTests(t *testing.T, root string) {
	t.Helper()
	for _, tc := range []struct {
		pkg, test string
	}{
		{"cmd/fid", "TestAdoptedExampleProcessExclusivity"},
		{"internal/export", "TestArchiveStopsAtFirstExpandedOverflow"},
	} {
		t.Run(tc.test, func(t *testing.T) { //nolint:paralleltest // Each probe changes the same directories.
			probe := freshnessProbe(t, root, tc.pkg, tc.test)
			cached := "ok  \tgithub.com/mbell-nzl/fid/" + tc.pkg + "\t(cached)\n"
			start := time.Now()
			if out, err := probe("first"); err != nil || strings.Contains(out, cached) || !strings.Contains(out, "--- PASS: "+tc.test+" (") {
				t.Fatalf("prime passing result: %v\n%s", err, out)
			}
			t.Logf("primed %s in %s", tc.test, time.Since(start).Round(time.Millisecond))
			probeUnrelatedFiles(t, root, probe, cached)
		})
	}
}

func probeUnrelatedFiles(t *testing.T, root string, probe func(string) (string, error), cached string) {
	t.Helper()
	assertCached := func(action string) {
		t.Helper()
		start := time.Now()
		if out, err := probe("second"); err != nil || !strings.Contains(out, cached) {
			t.Errorf("%s should reuse the passing result: %v\n%s", action, err, out)
			return
		}
		t.Logf("%s after %s (wall time %s)", strings.TrimSpace(cached), action, time.Since(start).Round(time.Millisecond))
	}
	for _, dir := range []string{".", ".cache"} {
		path := filepath.Join(root, dir, "fid_freshness_unrelated.txt")
		writeFreshnessInput(t, path, []byte("unrelated\n"))
		assertCached("creating an unrelated file in " + dir)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		assertCached("deleting an unrelated file in " + dir)
	}
}

func probeOptionalBuildInputs(t *testing.T, root string) {
	t.Helper()
	// A dependency-free module can build successfully before either optional
	// input exists. Use the actual helper, isolated from the real fid module.
	module := filepath.Join(root, "optional")
	for _, dir := range []string{"cmd/fid", "internal/gittest", "probe", "vendor"} {
		if err := os.MkdirAll(filepath.Join(module, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	helper, err := os.ReadFile(filepath.Join(root, "internal/gittest/cache_inputs.go"))
	if err != nil {
		t.Fatal(err)
	}
	writeFreshnessInput(t, filepath.Join(module, "internal/gittest/cache_inputs.go"), helper)
	writeFreshnessInput(t, filepath.Join(module, "go.mod"), []byte("module github.com/mbell-nzl/fid/optional\n\ngo 1.26.2\n"))
	writeFreshnessInput(t, filepath.Join(module, "cmd/fid/main.go"), []byte("package main\nfunc main() {}\n"))
	writeFreshnessInput(t, filepath.Join(module, "probe/build_test.go"), []byte(`package probe

import (
    "testing"
    "github.com/mbell-nzl/fid/optional/internal/gittest"
)

func TestBuiltFID(t *testing.T) {
    gittest.BuildFID(t, "..")
}
`))
	probe := freshnessProbe(t, root, "optional/probe", "TestBuiltFID")
	const cached = "ok  \tgithub.com/mbell-nzl/fid/optional/probe\t(cached)\n"
	for _, name := range []string{"go.sum", "vendor/modules.txt"} {
		if out, err := probe("first"); err != nil || !strings.Contains(out, "--- PASS: TestBuiltFID (") {
			t.Fatalf("prime passing result without %s: %v\n%s", name, err, out)
		}
		if out, err := probe("second"); err != nil || !strings.Contains(out, cached) {
			t.Fatalf("unchanged inputs should reuse the passing result before adding %s: %v\n%s", name, err, out)
		}
		path := filepath.Join(module, name)
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be absent before adding it: %v", name, err)
		}
		writeFreshnessInput(t, path, nil)
		if out, err := probe("second"); err != nil || strings.Contains(out, cached) || !strings.Contains(out, "--- PASS: TestBuiltFID (") {
			t.Errorf("adding %s should rerun the passing test: %v\n%s", name, err, out)
		}
	}
}

func writeFreshnessEmbeds(t *testing.T, root string) {
	t.Helper()
	// Only the child CLI imports show, so the outer export test's build does
	// not see the embedded files change.
	writeFreshnessInput(t, filepath.Join(root, "internal/show/fid_freshness_probe.go"), []byte(`package show

import (
	_ "embed"
	"os"
)

//go:embed fid_freshness_probe.txt
var freshnessRoot string

//go:embed testdata/freshness/message.txt
var freshnessNested string

func init() {
	if freshnessRoot != "initial\n" || freshnessNested != "initial\n" {
		println(`+strconv.Quote(freshnessEmbeddedMarker)+`)
		os.Exit(86)
	}
}
`))
	for _, name := range []string{freshnessEmbeddedRoot, freshnessEmbeddedNested} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFreshnessInput(t, path, []byte("initial\n"))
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
	path, prefix, suffix, want string
	rewrite                    func(string) string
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
	contents := string(original)
	if edit.rewrite != nil {
		contents = edit.rewrite(contents)
	}
	writeFreshnessInput(t, path, []byte(edit.prefix+contents+edit.suffix))
}

func withoutCobraModuleChecksum(contents string) string {
	lines := strings.SplitAfter(contents, "\n")
	return strings.Join(slices.DeleteFunc(lines, func(line string) bool {
		fields := strings.Fields(line)
		return len(fields) == 3 && fields[0] == "github.com/spf13/cobra" && !strings.HasSuffix(fields[1], "/go.mod")
	}), "")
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
