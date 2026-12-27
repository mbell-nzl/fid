package main

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/bootstrap"
	"github.com/mbell-nzl/fid/internal/checkrun"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/projectioncmp"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

var pristineWorkspaceRoot string

var issueMutationTestSequence uint64

var reusableWorkspaceFixtures = struct {
	sync.Mutex
	items map[string]*reusableWorkspaceFixture
}{items: make(map[string]*reusableWorkspaceFixture)}

type reusableWorkspaceFixture struct {
	sync.Mutex
	root   string
	values []string
}

func TestMain(m *testing.M) {
	if child, err := checkrun.LaunchChild(); child {
		if err != nil {
			os.Exit(125)
		}
		os.Exit(0)
	}
	// These disposable check processes exit inside TestLeanCheckChild, or
	// are killed. They must never allocate the suite's shared fixtures.
	if _, child := leanCheckChildMode(); child {
		os.Exit(m.Run())
	}
	exitCode := runCommandTestSuite(m)
	gittest.CompactTestLog()
	os.Exit(exitCode)
}

func runCommandTestSuite(m interface{ Run() int }) int {
	if err := gittest.Guard(); err != nil {
		fmt.Fprintf(os.Stderr, "guard git discovery: %v\n", err)
		return 1
	}
	if os.Getenv(runAsFIDVariable) != "" {
		return runAsFID()
	}
	ghCleanup, err := gittest.BlockGH()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer ghCleanup()
	configHome, err := gittest.MkdirTemp("", "fid-test-config-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create isolated user config: %v\n", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(configHome) }()
	if err := os.Setenv("XDG_CONFIG_HOME", configHome); err != nil {
		fmt.Fprintf(os.Stderr, "isolate user config: %v\n", err)
		return 1
	}
	// go env/build otherwise start a detached telemetry sidecar that can
	// recreate configHome after cleanup. This documented command writes only
	// the suite's isolated config; GOTELEMETRY is not a settable environment
	// variable. The off command itself opens no counters or sidecar.
	if err := disableGoTelemetry(configHome, os.UserConfigDir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// fid backup keeps its clone in the user cache, so no test may use ~/.cache.
	// Go's build cache defaults to a directory there, so pin it first: tests
	// that run go build keep the shared cache.
	if err := pinGoBuildCache(); err != nil {
		fmt.Fprintf(os.Stderr, "keep the Go build cache: %v\n", err)
		return 1
	}
	cacheHome, err := gittest.MkdirTemp("", "fid-test-cache-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create isolated user cache: %v\n", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(cacheHome) }()
	if err := os.Setenv("XDG_CACHE_HOME", cacheHome); err != nil {
		fmt.Fprintf(os.Stderr, "isolate user cache: %v\n", err)
		return 1
	}

	templateRoot, err := gittest.MkdirTemp("", "fid-pristine-workspace-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create pristine workspace root: %v\n", err)
		return 1
	}
	pristineWorkspaceRoot = templateRoot
	if err := gittest.InitRepository(templateRoot); err != nil {
		fmt.Fprintf(os.Stderr, "make pristine workspace a git repository: %v\n", err)
		_ = os.RemoveAll(templateRoot)
		return 1
	}
	_, err = bootstrap.InitializeWorkspace(bootstrap.InitOptions{
		WorkspaceRoot: templateRoot,
		MigrationsFS:  fidmigrations.FS,
		Prefix:        "FID",
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "initialize pristine workspace: %v\n", err)
		_ = os.RemoveAll(templateRoot)
		return 1
	}

	exitCode := m.Run()
	if err := cleanupReusableWorkspaceFixtures(); err != nil {
		fmt.Fprintf(os.Stderr, "remove reusable workspace fixtures: %v\n", err)
		if exitCode == 0 {
			exitCode = 1
		}
	}
	if err := os.RemoveAll(templateRoot); err != nil {
		fmt.Fprintf(os.Stderr, "remove pristine workspace root: %v\n", err)
		if exitCode == 0 {
			exitCode = 1
		}
	}
	return exitCode
}

// The resolver seam lets tests exercise config failures without the real home.
func disableGoTelemetry(configHome string, userConfigDir func() (string, error)) error {
	if goConfig, err := userConfigDir(); err != nil || goConfig != configHome {
		return fmt.Errorf("refuse to change Go telemetry outside isolated config: %q, %v", goConfig, err)
	}
	if output, err := exec.Command("go", "telemetry", "off").CombinedOutput(); err != nil {
		return fmt.Errorf("disable Go telemetry in isolated config: %w\n%s", err, output)
	}
	return nil
}

// The suite isolates XDG_CACHE_HOME, and Go's build cache defaults to a
// directory in it. Tests that run go build must keep the shared cache, or each
// run rebuilds everything into the temp directory.
func TestCommandTestsKeepTheSharedGoBuildCache(t *testing.T) {
	t.Parallel()
	output, err := exec.Command("go", "env", "GOCACHE").Output()
	if err != nil {
		t.Fatalf("go env GOCACHE: %v", err)
	}
	if cache := strings.TrimSpace(string(output)); strings.HasPrefix(cache, os.Getenv("XDG_CACHE_HOME")+string(filepath.Separator)) {
		t.Fatalf("GOCACHE = %s, inside the isolated user cache %s", cache, os.Getenv("XDG_CACHE_HOME"))
	}
}

// runAsFIDVariable, when set, makes the test binary fid itself: a test
// runs fid as a process of its own, with fid's normal environment, without
// building it.
const runAsFIDVariable = "FID_RUN_AS_FID"

// runAsFID runs fid's main with the binary's arguments, before any test
// runs, so nothing but fid writes to stdout.
func runAsFID() int {
	os.Args = append([]string{"fid"}, os.Args[1:]...)
	main()
	return 0
}

func commandRepositoryRoot() string {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		return ""
	}
	return filepath.Clean(filepath.Join(filepath.Dir(filename), "..", ".."))
}

func clonePristineWorkspace(t *testing.T) string {
	t.Helper()
	destination := gittest.TempDir(t)
	clonePristineWorkspaceInto(t, destination)
	return destination
}

func clonePristineWorkspaceInto(t *testing.T, destination string) {
	t.Helper()
	if pristineWorkspaceRoot == "" {
		t.Fatal("pristine workspace was not initialized")
	}
	if err := copyWorkspaceTree(pristineWorkspaceRoot, destination); err != nil {
		t.Fatalf("clone pristine workspace: %v", err)
	}
	if err := gittest.CheckRepository(destination); err != nil {
		t.Fatalf("clone pristine workspace: %v", err)
	}
}

// A bare origin inside .git stays out of the worktree and is copied with
// the repository. After copying, the caller rebinds origin's absolute URL.
func privateFixtureOrigin(workspace string) string {
	return filepath.Join(workspace, ".git", "fixture-origin.git")
}

func cloneReusableWorkspaceFixture(t *testing.T, key string, build func() (string, []string)) (string, []string) {
	t.Helper()
	return cloneReusableWorkspaceFixtureInto(t, key, "", build)
}

// A supplied destination keeps the fixed paths that display goldens require.
// The first caller may build there; the cached snapshot always has its own life.
func cloneReusableWorkspaceFixtureInto(t *testing.T, key, destination string, build func() (string, []string)) (string, []string) {
	t.Helper()
	fixture := reusableWorkspaceFixtureFor(key)
	fixture.Lock()
	defer fixture.Unlock()
	if fixture.root == "" {
		workspace, values := build()
		if err := gittest.CheckRepository(workspace); err != nil {
			t.Fatalf("build reusable workspace fixture: %v", err)
		}
		templateRoot, err := gittest.MkdirTemp("", "fid-reusable-workspace-")
		if err != nil {
			t.Fatalf("create reusable workspace fixture: %v", err)
		}
		if err := copyWorkspaceTree(workspace, templateRoot); err != nil {
			_ = os.RemoveAll(templateRoot)
			t.Fatalf("snapshot reusable workspace fixture: %v", err)
		}
		fixture.root = templateRoot
		fixture.values = append([]string(nil), values...)
		if destination == "" || destination == workspace {
			return workspace, append([]string(nil), values...)
		}
	}

	if destination == "" {
		destination = gittest.TempDir(t)
	} else if err := os.MkdirAll(destination, 0o755); err != nil {
		t.Fatalf("create reusable workspace destination: %v", err)
	}
	cloneWorkspaceTreeInto(t, fixture.root, destination)
	if err := gittest.CheckRepository(destination); err != nil {
		t.Fatalf("clone reusable workspace fixture: %v", err)
	}
	return destination, append([]string(nil), fixture.values...)
}

func reusableWorkspaceFixtureFor(key string) *reusableWorkspaceFixture {
	reusableWorkspaceFixtures.Lock()
	defer reusableWorkspaceFixtures.Unlock()
	fixture := reusableWorkspaceFixtures.items[key]
	if fixture == nil {
		fixture = &reusableWorkspaceFixture{}
		reusableWorkspaceFixtures.items[key] = fixture
	}
	return fixture
}

func cleanupReusableWorkspaceFixtures() error {
	reusableWorkspaceFixtures.Lock()
	defer reusableWorkspaceFixtures.Unlock()
	var firstErr error
	for key, fixture := range reusableWorkspaceFixtures.items {
		if fixture.root != "" {
			if err := os.RemoveAll(fixture.root); err != nil && firstErr == nil {
				firstErr = fmt.Errorf("remove %q: %w", key, err)
			}
		}
		delete(reusableWorkspaceFixtures.items, key)
	}
	return firstErr
}

func cloneWorkspaceTreeInto(t *testing.T, source, destination string) {
	t.Helper()
	if err := copyWorkspaceTree(source, destination); err != nil {
		t.Fatalf("clone reusable workspace fixture: %v", err)
	}
}

func copyWorkspaceTree(sourceRoot, destinationRoot string) error {
	return filepath.WalkDir(sourceRoot, func(sourcePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(sourceRoot, sourcePath)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		destinationPath := filepath.Join(destinationRoot, relative)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			return os.Mkdir(destinationPath, info.Mode().Perm())
		case info.Mode().IsRegular():
			return copyWorkspaceFile(sourcePath, destinationPath, info.Mode().Perm())
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(sourcePath)
			if err != nil {
				return err
			}
			return os.Symlink(target, destinationPath)
		default:
			return fmt.Errorf("unsupported workspace entry %q with mode %v", sourcePath, info.Mode())
		}
	})
}

func copyWorkspaceFile(source, destination string, mode fs.FileMode) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		_ = output.Close()
		return err
	}
	if err := output.Close(); err != nil {
		return err
	}
	info, err := input.Stat()
	if err != nil {
		return err
	}
	return os.Chtimes(destination, info.ModTime(), info.ModTime())
}

type workspaceSnapshotEntry struct {
	Mode fs.FileMode
	Data []byte
}

type workspacePersistenceSnapshot struct {
	database projectioncmp.Snapshot
	journal  map[string][]byte
}

func snapshotWorkspacePersistence(t *testing.T, workspace string) workspacePersistenceSnapshot {
	t.Helper()
	files := make(map[string][]byte)
	for _, path := range mustJournalPaths(t, workspace) {
		files[filepath.Base(path)] = mustReadCommandFile(t, path)
	}
	return workspacePersistenceSnapshot{
		database: snapshotCommandProjection(t, config.WorkspacePathsForRoot(workspace).DatabasePath),
		journal:  files,
	}
}

func (snapshot workspacePersistenceSnapshot) equal(other workspacePersistenceSnapshot) bool {
	return projectioncmp.Compare(snapshot.database, other.database) == nil && reflect.DeepEqual(snapshot.journal, other.journal)
}

func (snapshot workspacePersistenceSnapshot) eventCount() int {
	count := 0
	for _, data := range snapshot.journal {
		count += len(splitJournalLines(data))
	}
	return count
}

func (snapshot workspacePersistenceSnapshot) journalBytes() []byte {
	names := make([]string, 0, len(snapshot.journal))
	for name := range snapshot.journal {
		names = append(names, name)
	}
	sort.Strings(names)
	var data []byte
	for _, name := range names {
		data = append(data, snapshot.journal[name]...)
	}
	return data
}

type commandExecutionResult struct {
	stdout string
	stderr string
	err    error
}

func executeCommandForTest(workingDirectory string, args ...string) commandExecutionResult {
	args = withIssueMutationTestKey(args)
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	cmd := newRootCommandAt(workingDirectory)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return commandExecutionResult{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

func withIssueMutationTestKey(args []string) []string {
	args = migrateTask9RetainedMutationFixture(args)
	if (!isTypedIssueMutation(args) && !isTask9RetainedMutation(args)) || containsTestArgument(args, "--idempotency-key") {
		return args
	}
	return append(args, "--idempotency-key", fmt.Sprintf("mutation-test-%d", atomic.AddUint64(&issueMutationTestSequence, 1)))
}

func isTypedIssueMutation(args []string) bool {
	for index := 0; index+1 < len(args); index++ {
		if args[index] == "issue" && (args[index+1] == "create" || args[index+1] == "update" || args[index+1] == "transition") {
			return containsTestArgument(args, "--actor")
		}
	}
	return false
}

func migrateTask9RetainedMutationFixture(args []string) []string {
	if !isTask9RetainedMutation(args) || containsTestArgument(args, "--actor") {
		return args
	}
	for index := 0; index+1 < len(args); index++ {
		if args[index] != "--by" {
			continue
		}
		migrated := append([]string{}, args...)
		migrated[index] = "--actor"
		migrated[index+1] = "agent:" + args[index+1]
		return migrated
	}
	return args
}

func isTask9RetainedMutation(args []string) bool {
	for index := range args {
		if index+2 < len(args) && args[index] == "issue" && args[index+1] == "ac" && args[index+2] == "add" {
			return true
		}
		if index+2 < len(args) && args[index] == "issue" && args[index+1] == "label" && (args[index+2] == "add" || args[index+2] == "remove") {
			return true
		}
		if index+1 < len(args) && args[index] == "label" && args[index+1] == "add" {
			return true
		}
		if index+1 < len(args) && args[index] == "link" && (args[index+1] == "add" || args[index+1] == "remove") {
			return true
		}
	}
	return false
}

func containsTestArgument(args []string, target string) bool {
	for _, argument := range args {
		if argument == target {
			return true
		}
	}
	return false
}

func TestTask9RetainedMutationFixtureArgumentsUseActorAndIdempotency(t *testing.T) {
	t.Parallel()
	args := withIssueMutationTestKey([]string{"label", "add", "core", "--by", "developer"})
	if containsTestArgument(args, "--by") {
		t.Fatalf("retained fixture args = %v, want no V1 --by", args)
	}
	if !containsTestArgument(args, "--actor") || !containsTestArgument(args, "--idempotency-key") {
		t.Fatalf("retained fixture args = %v, want standalone actor and idempotency key", args)
	}
	for index := range args {
		if args[index] == "--actor" && (index+1 == len(args) || args[index+1] != "agent:developer") {
			t.Fatalf("retained fixture actor = %v, want agent:developer", args)
		}
	}
}

func TestTask9FixtureAdapterLeavesUnknownPolicyCommandUntouched(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"policy", "show"},
	} {
		got := withIssueMutationTestKey(args)
		if !reflect.DeepEqual(got, args) {
			t.Fatalf("fixture adapter(%v) = %v, want unchanged", args, got)
		}
	}
}

func TestPristineWorkspaceClonePreservesRebuildParityAndIsolation(t *testing.T) {
	t.Parallel()
	cloneA := clonePristineWorkspace(t)
	cloneB := clonePristineWorkspace(t)
	want := snapshotWorkspace(t, pristineWorkspaceRoot)
	if got := snapshotWorkspace(t, cloneA); !reflect.DeepEqual(got, want) {
		t.Fatal("first clone differs from pristine template")
	}
	if got := snapshotWorkspace(t, cloneB); !reflect.DeepEqual(got, want) {
		t.Fatal("second clone differs from pristine template")
	}

	runFIDCommand(t, cloneA, "issue", "create", "--kind", "task", "--title", "Fixture isolation", "--actor", "agent:developer")
	if got := snapshotWorkspace(t, cloneA); reflect.DeepEqual(got, want) {
		t.Fatal("mutated clone still equals pristine template")
	}
	if got := snapshotWorkspace(t, pristineWorkspaceRoot); !reflect.DeepEqual(got, want) {
		t.Fatal("mutation changed pristine template")
	}
	if got := snapshotWorkspace(t, cloneB); !reflect.DeepEqual(got, want) {
		t.Fatal("mutation crossed into sibling clone")
	}

	databasePath := config.WorkspacePathsForRoot(cloneA).DatabasePath
	beforeRebuild := snapshotCommandProjection(t, databasePath)
	if _, err := journal.RebuildWorkspace(cloneA, fidmigrations.FS); err != nil {
		t.Fatalf("rebuild cloned workspace: %v", err)
	}
	afterRebuild := snapshotCommandProjection(t, databasePath)
	if err := projectioncmp.Compare(beforeRebuild, afterRebuild); err != nil {
		t.Fatalf("cloned workspace projection differs after rebuild: %v", err)
	}
}

func TestConcurrentClonedWorkspaceCommandsRemainIsolated(t *testing.T) {
	t.Parallel()
	templateBefore := snapshotWorkspace(t, pristineWorkspaceRoot)
	type fixture struct {
		workspace string
		title     string
	}
	fixtures := []fixture{
		{clonePristineWorkspace(t), "Concurrent fixture alpha"},
		{clonePristineWorkspace(t), "Concurrent fixture beta"},
	}
	start := make(chan struct{})
	results := make(chan commandExecutionResult, len(fixtures))
	for _, item := range fixtures {
		item := item
		go func() {
			<-start
			results <- executeCommandForTest(item.workspace,
				"issue", "create", "--kind", "task", "--title", item.title, "--actor", "agent:developer")
		}()
	}
	close(start)
	for range fixtures {
		result := <-results
		if result.err != nil {
			t.Fatalf("concurrent command error = %v, stderr = %q", result.err, result.stderr)
		}
	}

	for index, item := range fixtures {
		journal := string(snapshotWorkspacePersistence(t, item.workspace).journalBytes())
		if !strings.Contains(journal, item.title) {
			t.Fatalf("workspace %d journal does not contain own title %q", index, item.title)
		}
		other := fixtures[(index+1)%len(fixtures)].title
		if strings.Contains(journal, other) {
			t.Fatalf("workspace %d journal contains sibling title %q", index, other)
		}
	}
	if got := snapshotWorkspace(t, pristineWorkspaceRoot); !reflect.DeepEqual(got, templateBefore) {
		t.Fatal("concurrent commands changed pristine template")
	}
}

func TestReusableWorkspaceFixtureBuildsOnceAndKeepsClonesIsolated(t *testing.T) {
	t.Parallel()
	var builds atomic.Int32
	key := filepath.Join(t.TempDir(), "reusable-fixture")
	build := func() (string, []string) {
		builds.Add(1)
		workspace := clonePristineWorkspace(t)
		if err := os.WriteFile(filepath.Join(workspace, "checkpoint.txt"), []byte("cached\n"), 0o600); err != nil {
			t.Fatalf("write reusable fixture checkpoint: %v", err)
		}
		return workspace, []string{"fixture-id"}
	}

	first, firstValues := cloneReusableWorkspaceFixture(t, key, build)
	second, secondValues := cloneReusableWorkspaceFixture(t, key, build)
	if builds.Load() != 1 {
		t.Fatalf("reusable fixture builds = %d, want 1", builds.Load())
	}
	if first == second || firstValues[0] != "fixture-id" || secondValues[0] != "fixture-id" {
		t.Fatalf("reusable fixture clones = (%q, %v) and (%q, %v), want distinct roots and preserved metadata", first, firstValues, second, secondValues)
	}

	firstValues[0] = "mutated"
	if err := os.WriteFile(filepath.Join(first, "checkpoint.txt"), []byte("changed\n"), 0o600); err != nil {
		t.Fatalf("mutate first reusable fixture clone: %v", err)
	}
	third, thirdValues := cloneReusableWorkspaceFixture(t, key, build)
	if builds.Load() != 1 || thirdValues[0] != "fixture-id" {
		t.Fatalf("reused fixture = builds %d metadata %v, want one build and immutable metadata", builds.Load(), thirdValues)
	}
	if got := string(readWorkspaceFixtureFile(t, filepath.Join(second, "checkpoint.txt"))); got != "cached\n" {
		t.Fatalf("second reusable fixture checkpoint = %q, want cached state", got)
	}
	if got := string(readWorkspaceFixtureFile(t, filepath.Join(third, "checkpoint.txt"))); got != "cached\n" {
		t.Fatalf("third reusable fixture checkpoint = %q, want cached state", got)
	}
}

func TestStatusAndLifecycleFixturesSharePreparedState(t *testing.T) {
	t.Parallel()
	status := newStatusFixture(t, 100*time.Hour)
	lifecycle := newLifecycleFixture(t)
	if got, want := readAllPolicyJournal(t, lifecycle.workspace), readAllPolicyJournal(t, status.workspace); got != want {
		t.Fatal("status and lifecycle fixtures must copy the same genesis")
	}
	if got, want := identityGit(t, lifecycle.workspace, "rev-parse", "origin/trunk"), identityGit(t, status.workspace, "rev-parse", "origin/trunk"); got != want {
		t.Fatal("status and lifecycle fixtures must copy the same trusted policy commit")
	}
}

func TestDoneBuildFixturesCopyPreparedStateAndBindTheirOwnHolds(t *testing.T) {
	t.Parallel()
	first, _, firstHold := doneBuildFixture(t, "standard", false)
	second, _, secondHold := doneBuildFixture(t, "standard", false)
	if got, want := identityGit(t, second.workspace, "rev-parse", "HEAD"), identityGit(t, first.workspace, "rev-parse", "HEAD"); got != want {
		t.Fatal("done fixtures must copy the same prepared task branch")
	}
	firstPreparation := readWorkspaceFixtureFile(t, filepath.Join(first.workspace, ".git", doneFixturePreparationFile))
	secondPreparation := readWorkspaceFixtureFile(t, filepath.Join(second.workspace, ".git", doneFixturePreparationFile))
	if !bytes.Equal(firstPreparation, secondPreparation) {
		t.Fatalf("done fixtures came from different preparations: %q and %q", firstPreparation, secondPreparation)
	}

	secondBefore := snapshotWorkspacePersistence(t, second.workspace)
	// Hand-off requires a hold and successful check belonging to this worktree.
	lifecycleResult(t, first.run(append([]string{"--json"}, doneHandoffArgs(firstHold)...)...), "task.handoff")
	identityGit(t, first.workspace, "push", "-q", "origin", "HEAD:refs/heads/first-only")
	if refs := identityGit(t, second.workspace, "ls-remote", "origin", "refs/heads/first-only"); refs != "" {
		t.Fatalf("first fixture's push reached the second fixture's origin: %q", refs)
	}
	if after := snapshotWorkspacePersistence(t, second.workspace); !after.equal(secondBefore) {
		t.Fatal("first fixture's hand-off changed the second fixture's ledger")
	}
	lifecycleResult(t, second.run(append([]string{"--json"}, doneHandoffArgs(secondHold)...)...), "task.handoff")
}

func snapshotWorkspace(t *testing.T, root string) map[string]workspaceSnapshotEntry {
	t.Helper()
	snapshot := make(map[string]workspaceSnapshotEntry)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		item := workspaceSnapshotEntry{Mode: info.Mode()}
		if info.Mode().IsRegular() {
			item.Data, err = os.ReadFile(path)
			if err != nil {
				return err
			}
		}
		snapshot[relative] = item
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot workspace %q: %v", root, err)
	}
	return snapshot
}

func readWorkspaceFixtureFile(t *testing.T, path string) []byte {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture file %q: %v", path, err)
	}
	return contents
}

// pinGoBuildCache sets GOCACHE to Go's default under the real user cache,
// unless it is already set, before the suite isolates XDG_CACHE_HOME.
func pinGoBuildCache() error {
	if os.Getenv("GOCACHE") != "" {
		return nil
	}
	userCache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	return os.Setenv("GOCACHE", filepath.Join(userCache, "go-build"))
}

func snapshotCommandProjection(t *testing.T, path string) projectioncmp.Snapshot {
	t.Helper()
	snapshot, err := projectioncmp.ReadFile(path, projectioncmp.CurrentBuild())
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
