package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCompactTestLogKeepsGoCacheInputs(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	root := filepath.Join(parent, "module")
	outside := filepath.Join(parent, "module-other")
	for _, dir := range []string{root, outside} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	input := filepath.Join(root, "input with spaces")
	if err := os.WriteFile(input, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(outside, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	aliasedInput := filepath.Join(alias, "input with spaces")
	aliasedMissing := filepath.Join(alias, "missing")
	dangling := filepath.Join(outside, "dangling")
	if err := os.Symlink(filepath.Join(root, "missing"), dangling); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(outside, "missing")
	first, second := filepath.Join(root, "first"), filepath.Join(root, "second")
	// Keep distinct operations and relative paths in each logged working
	// directory, including a return to a directory already visited.
	inputLines := []string{
		"getenv PATH", "getenv PATH", "getenv OTHER",
		"open " + input, "open " + input, "stat " + input,
		"open " + outside, "stat " + missing,
		"open " + aliasedInput, "stat " + aliasedInput,
		"stat " + filepath.Join(root, "missing"), "stat " + aliasedMissing, "stat " + dangling,
		"open relative file",
		"chdir " + first, "open relative file", "open relative file", "stat relative file",
		"chdir " + second, "open relative file", "stat relative file",
		"chdir " + first, "open relative file", "stat relative file",
		"chdir " + first, "getenv PATH",
		"chdir " + outside, "open relative file", "open relative file",
	}
	wantLines := []string{
		"getenv PATH", "getenv OTHER",
		"open " + input, "stat " + input,
		"open " + outside, "stat " + missing,
		"open " + aliasedInput, "stat " + aliasedInput,
		"stat " + filepath.Join(root, "missing"), "stat " + aliasedMissing, "stat " + dangling,
		"open relative file",
		"chdir " + first, "open relative file", "stat relative file",
		"chdir " + second, "open relative file", "stat relative file",
		"chdir " + first, "chdir " + first,
		"chdir " + outside, "open relative file",
	}
	log := "# test log\n" + strings.Join(inputLines, "\n") + "\n"
	want := "# test log\n" + strings.Join(wantLines, "\n") + "\n"
	for _, moduleRoot := range []string{root, alias} {
		path := writeTestLog(t, log)
		if err := compactTestLog(path, moduleRoot); err != nil {
			t.Fatal(err)
		}
		assertTestLog(t, path, want)
	}
}

func TestCompactTestLogDropsOnlyRemovedDisposableDirectories(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	root := filepath.Join(parent, "module")
	disposable := filepath.Join(parent, "disposable")
	live := filepath.Join(parent, "live")
	for _, dir := range []string{root, live} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(parent, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(root, "removed")
	aliased := filepath.Join(alias, "removed")
	removed := []string{disposable, inside, aliased, live}
	lines := []string{
		"open " + filepath.Join(disposable, "file"),
		"stat " + disposable,
		"open " + filepath.Join(disposable+"-sibling", "file"),
		"open " + filepath.Join(live, "file"),
		"open " + filepath.Join(inside, "file"),
		"stat " + filepath.Join(aliased, "file"),
		"chdir " + disposable,
		"open relative",
	}
	path := writeTestLog(t, "# test log\n"+strings.Join(lines, "\n")+"\n")
	if err := compactTestLog(path, root, removed...); err != nil {
		t.Fatal(err)
	}
	assertTestLog(t, path, "# test log\n"+strings.Join(lines[2:], "\n")+"\n")
}

func TestCompactTestLogPreservesUnknownFormats(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, log string }{
		{"header", "# test log v2\ngetenv PATH\n"},
		{"unknown operation", "# test log\ngetenv PATH\ngetenv PATH\nread file\n"},
		{"truncated", "# test log\ngetenv PATH\ngetenv PATH"},
		{"missing operand", "# test log\nopen\n"},
		{"empty operand", "# test log\nstat \n"},
		{"relative chdir", "# test log\nchdir relative\n"},
		{"blank line", "# test log\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := writeTestLog(t, tc.log)
			if err := compactTestLog(path, t.TempDir()); err == nil {
				t.Fatal("unknown log format was accepted")
			}
			assertTestLog(t, path, tc.log)
		})
	}
}

func writeTestLog(t *testing.T, log string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "testlog.txt")
	if err := os.WriteFile(path, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertTestLog(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("test log:\n%s\nwant:\n%s", got, want)
	}
}

// TestGoTestLogContract uses a real test binary. Its raw log must still have
// the format understood by our compactor, and Go must still invalidate a
// cached test after any of the inputs retained by the compactor changes.
func TestGoTestLogContract(t *testing.T) {
	t.Parallel()
	root := ResolvedPath(t, t.TempDir())
	outside := ResolvedPath(t, t.TempDir())
	writeCacheProbeFile(t, root, "go.mod", "module testlogprobe\n\ngo 1.26.2\n")
	for _, name := range []string{"gittest.go", "testlog.go"} {
		contents, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		writeCacheProbeFile(t, root, "internal/gittest/"+name, string(contents))
	}
	writeCacheProbeFile(t, root, "probe/inputs_test.go", testLogProbeSource)
	for _, name := range []string{"absolute file", "first/relative", "second/relative", "aliased", "stat-only"} {
		writeCacheProbeFile(t, root, "probe/"+name, "initial")
	}
	alias := filepath.Join(outside, "alias")
	if err := os.Symlink(filepath.Join(root, "probe"), alias); err != nil {
		t.Fatal(err)
	}
	writeCacheProbeFile(t, outside, "ignored", "initial")
	ignored := filepath.Join(outside, "ignored")
	aliased := filepath.Join(alias, "aliased")
	config := t.TempDir()
	env := append(os.Environ(), "XDG_CONFIG_HOME="+config, "GODEBUG=", "GOENV=off", "GOFLAGS=", "GOWORK=off",
		"FID_TEST_LOG_RAW=", "FID_TEST_LOG_VALUE=initial", "FID_TEST_LOG_ALIAS="+aliased, "FID_TEST_LOG_OUTSIDE="+ignored)
	run := func(dir, command string, overrides []string, args ...string) (string, error) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), command, args...)
		cmd.Dir = dir
		cmd.Env = append(slices.Clone(env), overrides...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run(root, "go", nil, "telemetry", "off"); err != nil {
		t.Fatalf("disable Go telemetry in scratch config: %v\n%s", err, out)
	}
	binary := filepath.Join(t.TempDir(), "probe.test")
	if out, err := run(root, "go", nil, "test", "-c", "-o", binary, "./probe"); err != nil {
		t.Fatalf("build log probe: %v\n%s", err, out)
	}
	probeDir := filepath.Join(root, "probe")
	raw, compacted := filepath.Join(outside, "raw.log"), filepath.Join(outside, "compacted.log")
	if out, err := run(probeDir, binary, []string{"FID_TEST_LOG_RAW=1"}, "-test.run=^TestInputs$", "-test.testlogfile="+raw); err != nil {
		t.Fatalf("generate raw Go test log: %v\n%s", err, out)
	}
	if out, err := run(probeDir, binary, nil, "-test.run=^TestInputs$", "-test.testlogfile="+compacted); err != nil {
		t.Fatalf("generate compacted Go test log: %v\n%s", err, out)
	}
	assertGoTestLogFormat(t, raw, compacted, probeDir, ignored, aliased)

	probe := func(overrides ...string) (string, error) {
		return run(root, "go", overrides, "test", "-run", "^TestInputs$", "./probe")
	}
	if out, err := probe(); err != nil || strings.Contains(out, "(cached)") {
		t.Fatalf("prime passing cache result: %v\n%s", err, out)
	}
	if out, err := probe(); err != nil || !strings.Contains(out, "(cached)") {
		t.Fatalf("reuse unchanged cache result: %v\n%s", err, out)
	}
	writeCacheProbeFile(t, outside, "ignored", "changed input")
	if out, err := probe(); err != nil || !strings.Contains(out, "(cached)") {
		t.Fatalf("editing an absolute input outside the module should reuse the passing result: %v\n%s", err, out)
	}
	writeCacheProbeFile(t, outside, "ignored", "initial")
	for _, name := range []string{"absolute file", "first/relative", "second/relative", "aliased", "stat-only"} {
		writeCacheProbeFile(t, root, "probe/"+name, "changed input")
		if out, err := probe(); err == nil || !strings.Contains(out, "changed "+name) {
			t.Errorf("editing %s should invalidate the cache: %v\n%s", name, err, out)
		}
		writeCacheProbeFile(t, root, "probe/"+name, "initial")
	}
	if out, err := probe("FID_TEST_LOG_VALUE=changed"); err == nil || !strings.Contains(out, "changed environment") {
		t.Errorf("editing the environment should invalidate the cache: %v\n%s", err, out)
	}
	// Go ignores the contents of an ordinary external file, but rechecks
	// its symlink destination at cache lookup. Both modes must notice when
	// that path starts naming an input inside the module.
	for _, mode := range []struct{ test, raw string }{
		{"TestInputsRaw", "1"},
		{"TestInputs", ""},
	} {
		runMode := func() (string, error) {
			return run(root, "go", []string{"FID_TEST_LOG_RAW=" + mode.raw}, "test", "-run", "^"+mode.test+"$", "./probe")
		}
		if out, err := runMode(); err != nil {
			t.Fatalf("%s: prime passing result: %v\n%s", mode.test, err, out)
		}
		if out, err := runMode(); err != nil || !strings.Contains(out, "(cached)") {
			t.Fatalf("%s: reuse unchanged result: %v\n%s", mode.test, err, out)
		}
		if err := os.Remove(ignored); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, "go.mod"), ignored); err != nil {
			t.Fatal(err)
		}
		if out, err := runMode(); err == nil || !strings.Contains(out, "changed outside") {
			t.Errorf("%s: external path now pointing inside module should invalidate the cache: %v\n%s", mode.test, err, out)
		}
		if err := os.Remove(ignored); err != nil {
			t.Fatal(err)
		}
		writeCacheProbeFile(t, outside, "ignored", "initial")
	}
}

func writeCacheProbeFile(t *testing.T, root, name, contents string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	// Go declines to cache newly written inputs. Use deterministic old mtimes.
	past := time.Unix(100, 0)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
}

func assertGoTestLogFormat(t *testing.T, raw, compacted, probeDir, ignored, aliased string) {
	t.Helper()
	rawBytes, err := os.ReadFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	compactedBytes, err := os.ReadFile(compacted)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the parser on the unmodified Go output so a new format
	// cannot silently stop compaction even if the tests still pass.
	if err := compactTestLog(raw, filepath.Dir(probeDir)); err != nil {
		t.Fatalf("Go wrote a test log with an unrecognised format: %v", err)
	}
	if !strings.HasPrefix(string(rawBytes), "# test log\n") || !strings.HasPrefix(string(compactedBytes), "# test log\n") {
		t.Fatal("Go changed the test log header")
	}
	rawLines, compactedLines := strings.Split(string(rawBytes), "\n"), strings.Split(string(compactedBytes), "\n")
	countLine := func(lines []string, line string) int {
		count := 0
		for _, candidate := range lines {
			if candidate == line {
				count++
			}
		}
		return count
	}
	for _, line := range []string{
		"getenv FID_TEST_LOG_VALUE", "open " + filepath.Join(probeDir, "absolute file"),
		"stat " + filepath.Join(probeDir, "stat-only"), "open " + aliased,
	} {
		if count := countLine(rawLines, line); count < 2 {
			t.Errorf("Go did not log repeated %q operations: %d", line, count)
		}
		if count := countLine(compactedLines, line); count != 1 {
			t.Errorf("compacted log has %d occurrences of %q, want one", count, line)
		}
	}
	if !strings.Contains(string(rawBytes), "\nopen "+ignored+"\n") || countLine(compactedLines, "open "+ignored) != 1 {
		t.Error("compaction should retain the reusable absolute input outside the module once")
	}
	disposableInput := func(line string) bool {
		return strings.HasPrefix(line, "open ") && strings.Contains(line, "fid-testlog-probe-") &&
			strings.HasSuffix(line, "/fixture-input")
	}
	if !slices.ContainsFunc(rawLines, disposableInput) || slices.ContainsFunc(compactedLines, disposableInput) {
		t.Error("compaction should drop reads in the test's removed temporary directory")
	}
	for _, dir := range []string{"first", "second"} {
		if !strings.Contains(string(compactedBytes), "\nchdir "+filepath.Join(probeDir, dir)+"\n") {
			t.Errorf("compacted log lost the change of directory to %s", dir)
		}
	}
	if !strings.Contains(string(rawBytes), "\nopen relative\n") || countLine(compactedLines, "open relative") != 2 {
		t.Error("compacted log should retain the relative read in each working directory")
	}
}

const testLogProbeSource = `package probe

import (
	"os"
	"path/filepath"
	"testing"
	"testlogprobe/internal/gittest"
)

func TestMain(m *testing.M) {
	if os.Getenv("FID_TEST_LOG_RAW") == "1" {
		os.Exit(m.Run())
	}
	os.Exit(gittest.Main(m))
}

func TestInputs(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil { t.Fatal(err) }
	read := func(label, path string) {
		t.Helper()
		for range 2 {
			data, err := os.ReadFile(path)
			if err != nil || string(data) != "initial" { t.Fatalf("changed %s: %s, %v", label, data, err) }
		}
	}
	for range 2 {
		if os.Getenv("FID_TEST_LOG_VALUE") != "initial" { t.Fatal("changed environment") }
		info, err := os.Stat(filepath.Join(cwd, "stat-only"))
		if err != nil || info.Size() != 7 { t.Fatalf("changed stat-only: %v", err) }
	}
	read("absolute file", filepath.Join(cwd, "absolute file"))
	read("aliased", os.Getenv("FID_TEST_LOG_ALIAS"))
	read("outside", os.Getenv("FID_TEST_LOG_OUTSIDE"))
	dir, err := gittest.MkdirTemp("", "fid-testlog-probe-")
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil { t.Error(err) }
	})
	file := filepath.Join(dir, "fixture-input")
	if err := os.WriteFile(file, []byte("initial"), 0600); err != nil { t.Fatal(err) }
	read("disposable", file)
	for _, dir := range []string{"first", "second"} {
		t.Chdir(filepath.Join(cwd, dir))
		read(dir+"/relative", "relative")
	}
}

func TestInputsRaw(t *testing.T) { TestInputs(t) }
`
