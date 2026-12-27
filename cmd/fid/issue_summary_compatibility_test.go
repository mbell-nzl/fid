package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/projectioncmp"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestIssueSummaryCompatibilityAcrossVersions(t *testing.T) {
	t.Parallel()
	previousFID := buildPreSummaryFID(t)
	previous := gittest.NewWorkspace(t)
	current := gittest.NewWorkspace(t)
	const actor = "human:mark"
	runPreSummaryFID(t, previousFID, previous, "init", "--prefix", "FID")
	created := runPreSummaryFID(t, previousFID, previous, "issue", "create", "--kind", "task", "--title", "Historical task",
		"--actor", actor, "--idempotency-key", "historical-create")
	id := requireObject(t, decodeCanonicalResult(t, created), "issue")["id"].(string)
	criterion := runPreSummaryFID(t, previousFID, previous, "issue", "ac", "add", id, "--text", "Keep the original criterion",
		"--ordinal", "1", "--actor", actor, "--idempotency-key", "historical-criterion")
	event := requireObject(t, decodeCommandJSONStructure(t, criterion).(map[string]any), "event")
	criterionAt, err := time.Parse(time.RFC3339, event["occurred_at"].(string))
	if err != nil {
		t.Fatal(err)
	}
	get := []string{"issue", "get", id}
	historical := runPreSummaryFID(t, previousFID, previous, get...)
	if err := os.CopyFS(config.LedgerDir(current), os.DirFS(config.LedgerDir(previous))); err != nil {
		t.Fatalf("copy pre-summary ledger: %v", err)
	}
	oldIssue := requireObject(t, decodeReadEnvelope(t, historical, "issue.get").Result, "issue")
	oldIssue["summary"] = nil
	oldIssue["edited_at"] = criterionAt.UTC().Format(time.RFC3339Nano)
	upgraded, _ := runFIDCommand(t, current, append([]string{"--json"}, get...)...)
	if got := requireObject(t, decodeReadEnvelope(t, upgraded, "issue.get").Result, "issue"); !reflect.DeepEqual(got, oldIssue) {
		t.Fatalf("upgraded issue = %v, want %v", got, oldIssue)
	}
	if !bytes.Equal(readSummaryCompatibilityJournal(t, current), readSummaryCompatibilityJournal(t, previous)) {
		t.Fatal("the first read with the current fid changed the old journal")
	}

	for _, args := range [][]string{
		{"issue", "create", "--kind", "task", "--title", "Another task", "--actor", actor, "--idempotency-key", "plain-create"},
		{"issue", "update", id, "--priority", "2", "--actor", actor, "--idempotency-key", "plain-update"},
	} {
		assertSummaryFreeEncodingMatches(t, previousFID, previous, current, args)
	}
	// The old reader can still reopen the new ledger through the summary-free writes.
	oldRead := runPreSummaryFID(t, previousFID, current, get...)
	if got := requireObject(t, decodeReadEnvelope(t, oldRead, "issue.get").Result, "issue")["priority"]; got != float64(2) {
		t.Fatalf("priority read by the pre-summary fid = %v, want 2", got)
	}
	assertSummaryRefusalAndRecovery(t, previousFID, current, id)
	assertPreSummaryDeferralReplays(t, previousFID)
}

func assertPreSummaryDeferralReplays(t *testing.T, previousFID string) {
	t.Helper()
	f, task := canonicalReviewFixtureWithClock(t, "standard", false, time.Now)
	in := reviewInput()
	in["findings"] = []any{reviewFinding("minor")}
	recorded, _ := lifecycleResult(t, recordReviewTask(t, f, in, "historical-deferral", "human:courier", task), "review.record")
	finding := requireObject(t, recorded, "round")["findings"].([]any)[0].(map[string]any)["id"].(string)
	historical := runPreSummaryFID(t, previousFID, f.workspace, "finding", "defer", finding,
		"--actor", "agent:builder", "--title", "Historical deferral")
	response := requireObject(t, decodeCanonicalResult(t, historical), "response")
	deferred := requireObject(t, response, "deferred_task")
	assertDeferredTaskSummary(t, deferred, nil)
	id := deferred["id"].(string)
	before := readSummaryCompatibilityJournal(t, f.workspace)
	if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
		t.Fatal("replay deferral from pre-summary fid:", err)
	}
	assertIssueSummary(t, f.workspace, id, nil)
	listed, _ := lifecycleResult(t, f.run("--json", "review", "list", task), "review.list")
	round := listed["rounds"].([]any)[0].(map[string]any)
	responses := round["findings"].([]any)[0].(map[string]any)["responses"].([]any)
	if len(responses) != 1 || !reflect.DeepEqual(responses[0], response) {
		t.Fatalf("replayed responses = %v, want %v", responses, response)
	}
	if !bytes.Equal(before, readSummaryCompatibilityJournal(t, f.workspace)) {
		t.Fatal("replay rewrote the historical deferral")
	}
}

func assertSummaryRefusalAndRecovery(t *testing.T, previousFID, workspace, id string) {
	t.Helper()
	const summary = "Explain why the historical task matters."
	args := []string{"--json", "issue", "update", id, "--summary", summary,
		"--actor", "human:mark", "--idempotency-key", "first-summary"}
	_, event := lifecycleResult(t, executeCommandForTest(workspace, args...), "issue.update")
	eventID := event.(map[string]any)["id"]
	assertIssueSummary(t, workspace, id, summary)
	before := snapshotWorkspacePersistence(t, workspace)

	get := []string{"issue", "get", id}
	refused := executePreSummaryFID(t, previousFID, workspace, get...)
	var exit *exec.ExitError
	if !errors.As(refused.err, &exit) || exit.ExitCode() != 6 || refused.stdout != "" {
		t.Fatalf("pre-summary fid returned %+v, want integrity exit 6 and no issue", refused)
	}
	assertJSONFailureCode(t, refused.stderr, "issue.get", "projection-failed")
	failure := requireObject(t, decodeCommandJSONStructure(t, refused.stderr).(map[string]any), "error")
	if got := requireObject(t, failure, "details")["event_id"]; got != eventID {
		t.Fatalf("replay stopped at %v, want first summary Event %v", got, eventID)
	}
	if !bytes.Equal(readSummaryCompatibilityJournal(t, workspace), before.journalBytes()) {
		t.Fatal("the pre-summary fid changed the journal on refusal")
	}

	assertIssueSummary(t, workspace, id, summary)
	after := snapshotWorkspacePersistence(t, workspace)
	if !before.equal(after) {
		t.Fatalf("recovery changed journal files or projected records: %v", projectioncmp.Compare(before.database, after.database))
	}
}

func assertSummaryFreeEncodingMatches(t *testing.T, previousFID, previous, current string, args []string) {
	t.Helper()
	oldBefore := readSummaryCompatibilityJournal(t, previous)
	newBefore := readSummaryCompatibilityJournal(t, current)
	oldReceipt := runPreSummaryFID(t, previousFID, previous, args...)
	newReceipt, _ := runFIDCommand(t, current, append([]string{"--json"}, args...)...)
	want := summaryFreeEventBytes(t, previous, oldBefore, oldReceipt, args[1])
	got := summaryFreeEventBytes(t, current, newBefore, newReceipt, args[1])
	if !bytes.Equal(got, want) {
		t.Fatalf("summary-free %s changed journal encoding\ncurrent: %s\npre-summary: %s", args[1], got, want)
	}
}

var (
	summaryCompatibilityEventID    = regexp.MustCompile(`EVT-\d{8}-\d{6,}`)
	summaryCompatibilityActivityID = regexp.MustCompile(`ACT-[0-9a-f]{6}`)
	summaryCompatibilityTime       = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z`)
)

func summaryFreeEventBytes(t *testing.T, workspace string, before []byte, receipt, operation string) []byte {
	t.Helper()
	line, found := bytes.CutPrefix(readSummaryCompatibilityJournal(t, workspace), before)
	if !found || bytes.Count(line, []byte("\n")) != 1 || !bytes.HasSuffix(line, []byte("\n")) {
		t.Fatalf("issue %s did not append exactly one Event: %q", operation, line)
	}
	// Mask only generated values. The bytes of every field, including embedded
	// receipt JSON and the request digest, are compared without re-encoding.
	if operation == "create" {
		id := requireObject(t, decodeCanonicalResult(t, receipt), "issue")["id"].(string)
		line = bytes.ReplaceAll(line, []byte(id), []byte("<issue-id>"))
	}
	line = summaryCompatibilityEventID.ReplaceAll(line, []byte("<event-id>"))
	line = summaryCompatibilityActivityID.ReplaceAll(line, []byte("<activity-id>"))
	return summaryCompatibilityTime.ReplaceAll(line, []byte("<time>"))
}

func readSummaryCompatibilityJournal(t *testing.T, workspace string) []byte {
	t.Helper()
	var payload []byte
	for _, path := range mustJournalPaths(t, workspace) {
		payload = append(payload, mustReadCommandFile(t, path)...)
	}
	return payload
}

func buildPreSummaryFID(t *testing.T) string {
	t.Helper()
	// Last commit on main before summary support. Materialise only the source
	// needed for a build from the local Git object store, without a checkout.
	const revision = "dc4af9e11c6abe84f769757934e74b6287553020"
	scratch := t.TempDir()
	archive := filepath.Join(scratch, "source.zip")
	cmd := exec.CommandContext(t.Context(), "git", "-C", commandRepositoryRoot(), "archive",
		"--format=zip", "--output="+archive, revision, "cmd", "internal", "migrations", "go.mod", "go.sum")
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("archive pre-summary fid %s from local Git history: %v\n%s", revision, err, output)
	}
	source := filepath.Join(scratch, "source")
	zipped, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := zipped.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := os.CopyFS(source, &zipped.Reader); err != nil {
		t.Fatalf("extract pre-summary fid source: %v", err)
	}
	binary := filepath.Join(scratch, "fid-before-summary")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	// The archived revision is fixed, so reuse its compiled packages across
	// runs even though each extraction has a different temporary path.
	cmd = exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-buildvcs=false", "-o", binary, "./cmd/fid")
	cmd.Dir = source
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build pre-summary fid %s: %v\n%s", revision, err, output)
	}
	return binary
}

func runPreSummaryFID(t *testing.T, binary, workspace string, args ...string) string {
	t.Helper()
	result := executePreSummaryFID(t, binary, workspace, args...)
	if result.err != nil || result.stderr != "" {
		t.Fatalf("pre-summary fid %v: %+v", args, result)
	}
	return result.stdout
}

func executePreSummaryFID(t *testing.T, binary, workspace string, args ...string) commandExecutionResult {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), binary, append([]string{"--json"}, args...)...)
	cmd.Dir = workspace
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return commandExecutionResult{stdout: stdout.String(), stderr: stderr.String(), err: err}
}
