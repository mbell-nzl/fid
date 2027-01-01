package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

// TestEveryProjectCommandRefusesOutsideAGitRepository runs every command that
// opens or creates a project in a directory that holds a ledger but is in no
// git repository. Each one refuses before touching the ledger.
func TestEveryProjectCommandRefusesOutsideAGitRepository(t *testing.T) {
	t.Parallel()
	outside := clonePristineWorkspace(t)
	ledger := filepath.Join(t.TempDir(), "ledger")
	if err := os.Rename(config.LedgerDir(outside), ledger); err != nil {
		t.Fatalf("move the ledger aside: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(outside, ".git")); err != nil {
		t.Fatalf("remove .git: %v", err)
	}
	// Put the ledger back where LedgerDir looks. A .git directory that holds
	// only the ledger is not a repository, so git finds none here.
	if err := os.MkdirAll(filepath.Dir(config.LedgerDir(outside)), 0o755); err != nil {
		t.Fatalf("create the ledger's parent: %v", err)
	}
	if err := os.Rename(ledger, config.LedgerDir(outside)); err != nil {
		t.Fatalf("put the ledger back: %v", err)
	}
	before := snapshotWorkspacePersistence(t, outside)
	assertEveryProjectCommandRefuses(t, outside, repositoryRefusal{
		message: "fid needs a git repository", reason: "not-a-repository", names: []string{outside},
	}, outside)
	if !before.equal(snapshotWorkspacePersistence(t, outside)) {
		t.Fatal("a refused command changed the ledger")
	}
}

// repositoryRefusal is the repository-unavailable failure a command gives
// when discovery refuses: its message, its reason, and the locations its
// detail names.
type repositoryRefusal struct {
	message, reason string
	names           []string
}

// assertEveryProjectCommandRefuses runs every command that opens or creates
// a project from start, with export import's --repository at start too. Each
// must refuse with want and exit 4, and leave every file under watched as it
// was.
func assertEveryProjectCommandRefuses(t *testing.T, start string, want repositoryRefusal, watched ...string) {
	t.Helper()
	inputs := t.TempDir()
	cases := projectCommandRefusalCases(t, start, inputs)
	if len(cases) != 68 {
		t.Fatalf("project commands = %d, want every project-opening leaf (68)", len(cases))
	}
	before := make([]map[string]workspaceSnapshotEntry, len(watched))
	for index, directory := range watched {
		before[index] = snapshotWorkspace(t, directory)
	}
	for _, item := range cases {
		modes := []bool{false}
		if item.json {
			modes = append(modes, true)
		}
		for _, jsonMode := range modes {
			args := item.args
			if jsonMode {
				args = append([]string{"--json"}, args...)
			}
			result := grammarExecute(start, args...)
			if cli.ExitCode(result.err) != 4 || result.stdout != "" {
				t.Errorf("%s (json %t): exit %d, result %#v; want refusal with exit 4", item.leaf, jsonMode, cli.ExitCode(result.err), result)
				continue
			}
			if !jsonMode {
				// The following path changes the wrap point of the partial detail.
				text := strings.Join(strings.Fields(result.stderr), " ")
				prefix := "✗ error: " + want.message + " reason: repository-unavailable; detail="
				if !strings.HasPrefix(text, prefix) {
					t.Errorf("%s Human refusal = %q", item.leaf, result.stderr)
				}
				continue
			}
			assertRepositoryRefusal(t, item.operation, want, result.stderr)
		}
	}
	for index, directory := range watched {
		if !reflect.DeepEqual(before[index], snapshotWorkspace(t, directory)) {
			t.Errorf("a refused command changed %s", directory)
		}
	}
}

type projectCommandRefusalCase struct {
	leaf, operation string
	json            bool
	args            []string
}

// projectCommandRefusalCases builds, for every project command, arguments
// that pass grammar and input checks, so the command reaches discovery.
func projectCommandRefusalCases(t *testing.T, outside, inputs string) []projectCommandRefusalCase {
	t.Helper()
	root := newRootCommandAt(outside)
	leaves, _ := grammarCommands(root)
	for _, path := range [][]string{{"journal", "inspect"}, {"sql"}} {
		leaf, _, err := root.Find(path)
		if err != nil {
			t.Fatalf("find %v: %v", path, err)
		}
		leaves = append(leaves, leaf)
	}
	cases := []projectCommandRefusalCase{}
	for _, leaf := range leaves {
		key := rootCommandKey(leaf)
		if key == "export validate" || key == "maintenance vacuum" || key == "maintenance accept-build" {
			continue // They touch no project.
		}
		args := append(strings.Fields(key), projectCommandPositionals(key, inputs, len(strings.Fields(leaf.Use))-1)...)
		if leaf.Flags().Lookup("input") != nil {
			path := filepath.Join(inputs, strings.ReplaceAll(key, " ", "-")+".json")
			writeActivationInput(t, path, projectCommandInput(t, key))
			args = append(args, "--input", path)
		}
		for _, name := range []string{"actor", "idempotency-key"} {
			if leaf.Flags().Lookup(name) != nil {
				args = append(args, "--"+name, grammarValidFlag(name))
			}
		}
		args = append(args, projectCommandFlags(key, outside)...)
		operation := leafOperation(leaf)
		if key == "next" {
			operation = "next.claim" // --actor needs --claim, which takes the task
		}
		cases = append(cases, projectCommandRefusalCase{leaf: key, operation: operation, json: !diagnosticLeaf(leaf), args: args})
	}
	sort.Slice(cases, func(i, j int) bool { return cases[i].leaf < cases[j].leaf })
	return cases
}

func projectCommandPositionals(key, inputs string, count int) []string {
	switch key {
	case "sql":
		return []string{"SELECT 1"}
	case "export create", "export import":
		return []string{filepath.Join(inputs, "archive.zip")}
	}
	values := []string{}
	for range count {
		values = append(values, "ID-1")
	}
	return values
}

// projectCommandFlags supplies the required flags of leaves without --input.
func projectCommandFlags(key, outside string) []string {
	switch key {
	case "merge epic-record":
		return []string{"--head", strings.Repeat("a", 40), "--base", strings.Repeat("b", 40), "--handoff", "HOF-aaaaaa", "--pr", "https://github.com/owner/repo/pull/1", "--run-id", "EPR-aaaaaa", "--branch", "epic/FID-aaaaaa"}
	case "merge record":
		return []string{"--head", strings.Repeat("a", 40), "--handoff", "HOF-aaaaaa", "--attempt", "attempt"}
	case "merge finish":
		return []string{"--outcome", "unknown"}
	case "merge clear":
		return []string{"--reason", "Refusal"}
	case "epic validation add", "epic validation update":
		return []string{"--claim", "Claim", "--verifier", "review:code"}
	case "epic validation pass":
		return []string{"--reason", "Reviewed"}
	case "usage record":
		return []string{"--hold", "HLD-aaaaaa", "--tool", "codex", "--tool-output", filepath.Join(outside, "agent.stdout")}
	case "handoff":
		return []string{"--hold", "HLD-aaaaaa", "--pr", "https://github.com/owner/repo/pull/1"}
	case "check":
		return []string{"--hold", "HLD-aaaaaa", "--actor", "agent:builder", "--idempotency-key", "check"}
	case "start":
		return []string{"--hold", "HLD-aaaaaa", "--actor", "agent:builder", "--idempotency-key", "start"}
	case "heartbeat":
		return []string{"--hold", "HLD-1"}
	case "park":
		return []string{"--hold", "HLD-1", "--interrupted", "--reason", "Refusal"}
	case "answer":
		return nil
	case "rework ci-failure":
		return []string{"--handoff", "HOF-aaaaaa", "--head", strings.Repeat("a", 40), "--check", "quality", "--run", "1", "--attempt", "1", "--url", "https://github.com/owner/repo/actions/runs/1"}
	case "rework allow":
		return []string{"--rounds", "1", "--reason", "Refusal"}
	case "done":
		return []string{"--actor", "agent:finisher"}
	case "waive":
		return []string{"--actor", "human:mark", "--reason", "Refusal", "--lane", "routine"}
	case "approve", "hold", "epic approve", "epic pre-approve", "epic withdraw":
		return []string{"--actor", "human:mark", "--reason", "Refusal"}
	case "takeover", "finding close":
		return []string{"--reason", "Refusal"}
	case "finding answer":
		return []string{"--text", "Refusal"}
	case "finding defer":
		return []string{"--title", "Refusal"}
	case "issue create":
		return []string{"--kind", "task", "--title", "refusal"}
	case "issue transition":
		return []string{"--to", "done"}
	case "issue move":
		return []string{"--epic", "FID-epic", "--reason", "Regroup"}
	case "issue update":
		return []string{"--title", "refusal"}
	case "issue ac add":
		return []string{"--text", "refusal", "--ordinal", "1"}
	case "link add", "link remove":
		return []string{"--from-type", "issue", "--to-type", "issue"}
	case "link list":
		return []string{"--type", "issue"}
	case "next":
		return []string{"--claim", "--model", "codex/gpt-6.1-sol"}
	case "export import":
		return []string{"--repository", outside}
	}
	return nil
}

// projectCommandInput returns the leaf's --example template with its
// placeholders made structurally valid.
func projectCommandInput(t *testing.T, key string) map[string]any {
	t.Helper()
	descriptor, ok := inputDescriptorRegistry[key]
	if !ok {
		t.Fatalf("%s has --input but no descriptor", key)
	}
	data, err := cli.InputExample(descriptor)
	if err != nil {
		t.Fatalf("%s example: %v", key, err)
	}
	var input map[string]any
	if err := json.Unmarshal(data, &input); err != nil {
		t.Fatalf("%s example: %v", key, err)
	}
	digest := "sha256:" + strings.Repeat("a", 64)
	var fix func(any) any
	fix = func(value any) any {
		switch typed := value.(type) {
		case map[string]any:
			for name, member := range typed {
				typed[name] = fix(member)
			}
			if _, ok := typed["component_digests"]; ok {
				typed["component_digests"] = []any{digest, "sha256:" + strings.Repeat("b", 64)}
			}
		case []any:
			for index, member := range typed {
				typed[index] = fix(member)
			}
		case string:
			switch typed {
			case "<head-oid>":
				return strings.Repeat("a", 40)
			case "<sha256-digest>":
				return digest
			case "<timestamp>":
				return "2026-11-04T00:00:00Z"
			}
		}
		return value
	}
	return fix(input).(map[string]any)
}

func assertRepositoryRefusal(t *testing.T, operation string, want repositoryRefusal, stderr string) {
	t.Helper()
	var envelope struct {
		OK        bool   `json:"ok"`
		Operation string `json:"operation"`
		Error     struct {
			Code      string         `json:"code"`
			Category  string         `json:"category"`
			Message   string         `json:"message"`
			Retryable bool           `json:"retryable"`
			Subject   any            `json:"subject"`
			Details   map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stderr), &envelope); err != nil {
		t.Errorf("%s refusal: %v\nstderr=%q", operation, err, stderr)
		return
	}
	failure := envelope.Error
	detail, _ := failure.Details["detail"].(string)
	if envelope.OK || envelope.Operation != operation || failure.Code != "repository-unavailable" || failure.Category != "precondition" ||
		failure.Message != want.message || !failure.Retryable || failure.Subject != nil || len(failure.Details) != 2 ||
		failure.Details["reason"] != want.reason {
		t.Errorf("%s refusal = %s, want repository-unavailable %s with message %q", operation, stderr, want.reason, want.message)
	}
	for _, name := range want.names {
		if !strings.Contains(detail, name) {
			t.Errorf("%s refusal detail %q does not name %q", operation, detail, name)
		}
	}
}

func TestCommandsThatTouchNoProjectWorkOutsideAGitRepository(t *testing.T) {
	t.Parallel()
	archive := filepath.Join(t.TempDir(), "fid-export.zip")
	if created := executeCommandForTest(clonePristineWorkspace(t), "--json", "export", "create", archive); created.err != nil {
		t.Fatalf("export create = %#v", created)
	}
	outside := t.TempDir()
	for _, args := range [][]string{
		{"--help"},
		{"issue", "create", "--help"},
		{"completion", "bash"},
		{"--json", "export", "validate", archive},
	} {
		result := grammarExecute(outside, args...)
		if result.err != nil || result.stdout == "" || result.stderr != "" {
			t.Fatalf("fid %s outside a repository = %#v, want success", strings.Join(args, " "), result)
		}
	}
	vacuum := grammarExecute(outside, "--json", "maintenance", "vacuum")
	if cli.ExitCode(vacuum.err) != 5 || !strings.Contains(vacuum.stderr, `"code":"capability-unavailable"`) {
		t.Fatalf("maintenance vacuum outside a repository = %#v, want its unchanged capability-unavailable", vacuum)
	}
}

// TestProjectCommandsUseTheWorktreeTopLevel covers discovery from a
// subdirectory, --project as git -C, and the three commands that read the
// ledger without resolving a project.
func TestProjectCommandsUseTheWorktreeTopLevel(t *testing.T) {
	t.Parallel()
	workspace := clonePristineWorkspace(t)
	nested := filepath.Join(workspace, "nested", "deeper")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("MkdirAll(nested) error = %v", err)
	}
	created := executeCommandForTest(nested, "--json", "issue", "create", "--kind", "task", "--title", "From a subdirectory", "--actor", "agent:developer")
	if created.err != nil {
		t.Fatalf("issue create from a subdirectory = %#v", created)
	}
	var envelope struct {
		Result struct {
			Issue struct{ ID string } `json:"issue"`
		} `json:"result"`
		Event struct{ ID string } `json:"event"`
	}
	if err := json.Unmarshal([]byte(created.stdout), &envelope); err != nil {
		t.Fatalf("issue create response: %v\n%s", err, created.stdout)
	}
	issueID := envelope.Result.Issue.ID
	outside := t.TempDir()
	parent, name := filepath.Split(workspace)
	for _, item := range []struct {
		name, directory string
		args            []string
	}{
		{"subdirectory", nested, nil},
		{"--project subdirectory", outside, []string{"--project", nested}},
		{"relative --project", parent, []string{"--project", filepath.Join(name, "nested")}},
	} {
		listed := executeCommandForTest(item.directory, append(item.args, "--json", "issue", "list")...)
		if listed.err != nil || !strings.Contains(listed.stdout, `"id":"`+issueID+`"`) {
			t.Fatalf("%s: issue list = %#v, want %s", item.name, listed, issueID)
		}
	}
	inspected := executeCommandForTest(nested, "journal", "inspect", envelope.Event.ID)
	if inspected.err != nil || !strings.Contains(inspected.stdout, `"event_id":"`+envelope.Event.ID+`"`) {
		t.Fatalf("journal inspect from a subdirectory = %#v", inspected)
	}
	queried := executeCommandForTest(nested, "sql", "SELECT id FROM issues")
	if queried.err != nil || !strings.Contains(queried.stdout, issueID) {
		t.Fatalf("sql from a subdirectory = %#v", queried)
	}
}

func TestALedgerBelowTheTopLevelIsNotAProject(t *testing.T) {
	t.Parallel()
	workspace := gittest.NewWorkspace(t)
	nested := filepath.Join(workspace, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatalf("Mkdir(nested) error = %v", err)
	}
	// nested is not a repository, so this is where its ledger would be if it
	// were one: below the top level, where fid never looks.
	if err := os.MkdirAll(config.LedgerDir(nested), 0o755); err != nil {
		t.Fatalf("create nested ledger: %v", err)
	}
	if err := copyWorkspaceTree(config.LedgerDir(pristineWorkspaceRoot), config.LedgerDir(nested)); err != nil {
		t.Fatalf("copy the pristine ledger below the top level: %v", err)
	}
	for _, directory := range []string{workspace, nested} {
		result := executeCommandForTest(directory, "--json", "issue", "list")
		if cli.ExitCode(result.err) != 3 || !strings.Contains(result.stderr, `"code":"project-not-found"`) {
			t.Fatalf("issue list from %q = %#v, want project-not-found", directory, result)
		}
	}
}

func TestInitFromASubdirectoryInitializesTheTopLevel(t *testing.T) {
	t.Parallel()
	for _, viaProject := range []bool{false, true} {
		workspace := gittest.NewNamedWorkspace(t, "toplevel")
		nested := filepath.Join(workspace, "nested")
		if err := os.Mkdir(nested, 0o755); err != nil {
			t.Fatalf("Mkdir(nested) error = %v", err)
		}
		directory, args := nested, []string{"--json", "init"}
		if viaProject {
			directory, args = t.TempDir(), []string{"--project", nested, "--json", "init"}
		}
		result := grammarExecute(directory, args...)
		if result.err != nil {
			t.Fatalf("init from a subdirectory (--project %t) = %#v", viaProject, result)
		}
		project := decodeCanonicalResult(t, result.stdout)["project"].(map[string]any)
		if want := gittest.ResolvedPath(t, workspace); project["root"] != want || project["issue_prefix"] != "TOPLEVEL" {
			t.Fatalf("init from a subdirectory (--project %t) project = %#v, want root %q and prefix TOPLEVEL", viaProject, project, want)
		}
		if _, err := os.Stat(filepath.Join(config.LedgerDir(workspace), "config.toml")); err != nil {
			t.Fatalf("top-level ledger: %v", err)
		}
		if entries, err := os.ReadDir(nested); err != nil || len(entries) != 0 {
			t.Fatalf("subdirectory holds %v (%v), want nothing from init", entries, err)
		}
	}
}

func TestInitAndImportReportTheRealPathOfASymlinkedRepository(t *testing.T) {
	t.Parallel()
	links := t.TempDir()
	workspace := gittest.NewWorkspace(t)
	alias := filepath.Join(links, "workspace")
	if err := os.Symlink(workspace, alias); err != nil {
		t.Fatalf("Symlink(workspace) error = %v", err)
	}
	initialized := grammarExecute(t.TempDir(), "--project", alias, "--json", "init", "--prefix", "FID")
	if initialized.err != nil {
		t.Fatalf("init through a symlink = %#v", initialized)
	}
	if root, want := decodeCanonicalResult(t, initialized.stdout)["project"].(map[string]any)["root"], gittest.ResolvedPath(t, workspace); root != want {
		t.Fatalf("init project.root = %v, want real path %q", root, want)
	}

	archive := filepath.Join(t.TempDir(), "fid-export.zip")
	if created := executeCommandForTest(workspace, "--json", "export", "create", archive); created.err != nil {
		t.Fatalf("export create = %#v", created)
	}
	for _, through := range []string{"symlink", "subdirectory"} {
		target := gittest.NewWorkspace(t)
		repository := filepath.Join(links, "target")
		if through == "symlink" {
			if err := os.Symlink(target, repository); err != nil {
				t.Fatalf("Symlink(target) error = %v", err)
			}
		} else {
			repository = filepath.Join(target, "nested")
			if err := os.Mkdir(repository, 0o755); err != nil {
				t.Fatalf("Mkdir(nested) error = %v", err)
			}
		}
		imported := grammarExecute(t.TempDir(), "--json", "export", "import", archive, "--repository", repository, "--idempotency-key", "import-"+through)
		if imported.err != nil {
			t.Fatalf("export import through a %s = %#v", through, imported)
		}
		if root, want := decodeCanonicalResult(t, imported.stdout)["import"].(map[string]any)["target_root"], gittest.ResolvedPath(t, target); root != want {
			t.Fatalf("import through a %s target_root = %v, want top level %q", through, root, want)
		}
		if _, err := os.Stat(filepath.Join(config.LedgerDir(target), "config.toml")); err != nil {
			t.Fatalf("imported ledger through a %s: %v", through, err)
		}
	}
}
