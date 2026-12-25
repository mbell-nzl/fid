package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
)

func TestIssueCreateSetsOptionalSummary(t *testing.T) {
	t.Parallel()
	root := clonePristineWorkspace(t)
	epic := createIssueWithSummary(t, root, "epic", "Summary epic", "Begins with an epic.", "--scheduling", "prioritised")
	task := createIssueWithSummary(t, root, "task", "Summary task", "  Explains why this task exists.  ", "--epic", epic)
	boundary := strings.Repeat("界", 500)
	subtask := createIssueWithSummary(t, root, "subtask", "Summary subtask", "  "+boundary+"  ", "--parent", task)
	for id, want := range map[string]string{
		epic: "Begins with an epic.", task: "Explains why this task exists.", subtask: boundary,
	} {
		assertIssueSummary(t, root, id, want)
	}
	created, _ := lifecycleResult(t, executeCommandForTest(root, "--json", "issue", "create", "--kind", "task",
		"--title", "A task without a summary", "--actor", "human:mark"), "issue.create")
	issue := requireObject(t, created, "issue")
	assertNull(t, issue, "summary")
	assertIssueSummary(t, root, issue["id"].(string), nil)
}

func TestIssueSummaryRefusalsRecordNothing(t *testing.T) {
	t.Parallel()
	root := clonePristineWorkspace(t)
	_, receipt := runFIDCommand(t, root, "issue", "create", "--kind", "task", "--title", "Summary refusals", "--actor", "human:mark")
	id := parseCreatedIssueID(t, receipt)
	before := snapshotWorkspacePersistence(t, root)
	for _, test := range []struct {
		name, value, rule string
	}{
		{"blank", " \t ", "summary is required"},
		{"newline", "first\nsecond", "control character"},
		{"Unicode line separator", "first\u2028second", "line break"},
		{"control", "first\x7fsecond", "control character"},
		{"Unicode control", "first\u0085second", "control character"},
		{"invalid UTF-8", "bad\xfftext", "summary must be valid UTF-8"},
		{"over limit", strings.Repeat("界", 501), "500 characters"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			for _, command := range [][]string{
				{"create", "--kind", "task", "--title", "Summary refused"},
				{"update", id},
			} {
				args := append([]string{"--json", "issue"}, command...)
				args = append(args, "--summary", test.value, "--actor", "human:mark")
				assertSummaryRefusal(t, root, "issue."+command[0], test.rule, args)
			}
		})
	}
	t.Cleanup(func() {
		if !before.equal(snapshotWorkspacePersistence(t, root)) {
			t.Error("refused summary changed the projection or journal")
		}
	})
}

func TestIssueUpdateSetsChangesAndClearsSummary(t *testing.T) {
	t.Parallel()
	root := clonePristineWorkspace(t)
	_, receipt := runFIDCommand(t, root, "issue", "create", "--kind", "task", "--title", "Summary changes", "--actor", "human:mark")
	id := parseCreatedIssueID(t, receipt)
	base := []string{"--json", "issue", "update", id, "--actor", "human:mark"}
	for _, change := range []struct {
		flags    []string
		from, to any
	}{
		{[]string{"--summary", "  First explanation.  "}, nil, "First explanation."},
		{[]string{"--summary", " " + strings.Repeat("é", 500) + " "}, "First explanation.", strings.Repeat("é", 500)},
		{[]string{"--clear-summary"}, strings.Repeat("é", 500), nil},
	} {
		result, _ := lifecycleResult(t, executeCommandForTest(root, append(base, change.flags...)...), "issue.update")
		want := []any{map[string]any{"field": "summary", "from": change.from, "to": change.to}}
		if !reflect.DeepEqual(result["changes"], want) {
			t.Fatalf("changes = %v, want %v", result["changes"], want)
		}
		assertSummaryValue(t, requireObject(t, result, "issue"), change.to)
		assertIssueSummary(t, root, id, change.to)
		if change.from == nil {
			result, _ := lifecycleResult(t, executeCommandForTest(root, append(base, "--priority", "1")...), "issue.update")
			assertSummaryValue(t, requireObject(t, result, "issue"), change.to)
			assertIssueSummary(t, root, id, change.to)
		}
	}
	before := snapshotWorkspacePersistence(t, root)
	assertSummaryRefusal(t, root, "issue.update", "--clear-summary and --summary are mutually exclusive",
		append(base, "--clear-summary", "--summary", "Conflict."))
	assertSummaryRefusal(t, root, "issue.update", "at least one field must change", append(base, "--clear-summary"))
	if !before.equal(snapshotWorkspacePersistence(t, root)) {
		t.Fatal("refused summary update changed the projection or journal")
	}
}

func createIssueWithSummary(t *testing.T, root, kind, title, summary string, flags ...string) string {
	t.Helper()
	args := []string{"--json", "issue", "create", "--kind", kind, "--title", title, "--summary", summary, "--actor", "human:mark"}
	result, _ := lifecycleResult(t, executeCommandForTest(root, append(args, flags...)...), "issue.create")
	issue := requireObject(t, result, "issue")
	if issue["summary"] != strings.TrimSpace(summary) {
		t.Fatalf("created issue summary = %q, want %q", issue["summary"], strings.TrimSpace(summary))
	}
	return issue["id"].(string)
}

func assertIssueSummary(t *testing.T, root, id string, want any) {
	t.Helper()
	output, _ := runFIDCommand(t, root, "--json", "issue", "get", id)
	issue := requireObject(t, decodeReadEnvelope(t, output, "issue.get").Result, "issue")
	assertSummaryValue(t, issue, want)
}

func assertSummaryRefusal(t *testing.T, root, operation, rule string, args []string) {
	t.Helper()
	result := executeCommandForTest(root, args...)
	if cli.ExitCode(result.err) != 2 || result.stdout != "" || !strings.Contains(result.stderr, rule) {
		t.Fatalf("%s = %#v, want exit 2 with %q", operation, result, rule)
	}
	assertJSONFailureCode(t, result.stderr, operation, "invalid-argument")
}

func TestShowPrintsSummaryUnderTitleAndWrapsAtWords(t *testing.T) {
	t.Parallel()
	root := clonePristineWorkspace(t)
	_, receipt := runFIDCommand(t, root, "issue", "create", "--kind", "task", "--title", "Summarised task", "--actor", "human:mark")
	id := parseCreatedIssueID(t, receipt)
	without, _ := runFIDCommand(t, root, "show", id)
	const first = "The backup should capture the state a person needs when the"
	const second = "original working copy is gone."
	summary := first + " " + second
	runFIDCommand(t, root, "issue", "update", id, "--summary", summary, "--actor", "human:mark")
	output, _ := runFIDCommand(t, root, "show", id)
	titleStart := strings.Index(without, "Summarised task")
	if titleStart < 0 {
		t.Fatalf("missing title in %q", without)
	}
	titleEnd := titleStart + strings.IndexByte(without[titleStart:], '\n')
	want := without[:titleEnd] + "\n    " + first + "\n    " + second + without[titleEnd:]
	if output != want {
		t.Fatalf("show with summary:\n%s\nwant:\n%s", output, want)
	}
	shown, _ := runFIDCommand(t, root, "--json", "show", id)
	assertSummaryValue(t, requireObject(t, decodeReadEnvelope(t, shown, "issue.show").Result, "issue"), summary)

	runFIDCommand(t, root, "issue", "update", id, "--clear-summary", "--actor", "human:mark")
	cleared, _ := runFIDCommand(t, root, "show", id)
	if cleared != without {
		t.Fatalf("show after clear = %q, want %q", cleared, without)
	}
	shown, _ = runFIDCommand(t, root, "--json", "show", id)
	assertNull(t, requireObject(t, decodeReadEnvelope(t, shown, "issue.show").Result, "issue"), "summary")
}

func TestIssueSummaryAppearsInJSONListsAndReferences(t *testing.T) {
	t.Parallel()
	root := clonePristineWorkspace(t)
	const epicSummary = "Why the epic exists."
	const taskSummary = "Why the task exists."
	const standaloneSummary = "Why the standalone task exists."
	epic := createIssueWithSummary(t, root, "epic", "Example epic", epicSummary, "--scheduling", "prioritised")
	task := createIssueWithSummary(t, root, "task", "Example task", taskSummary, "--epic", epic)
	standalone := createIssueWithSummary(t, root, "task", "Standalone task", standaloneSummary, "--lane", "standard")
	runFIDCommand(t, root, "link", "add", standalone, "blocks", task,
		"--from-type", "issue", "--to-type", "issue", "--actor", "human:mark")

	output, _ := runFIDCommand(t, root, "--json", "show", epic)
	result := decodeReadEnvelope(t, output, "issue.show").Result
	assertSummaryValue(t, findSummaryIssue(t, result, "children", task), taskSummary)

	output, _ = runFIDCommand(t, root, "--json", "show", task)
	result = decodeReadEnvelope(t, output, "issue.show").Result
	assertSummaryValue(t, requireObject(t, result, "epic"), epicSummary)
	assertSummaryValue(t, findSummaryIssue(t, result, "blocked_by", standalone), standaloneSummary)

	output, _ = runFIDCommand(t, root, "--json", "issue", "list")
	result = decodeReadEnvelope(t, output, "issue.list").Result
	assertSummaryValue(t, findSummaryIssue(t, result, "issues", task), taskSummary)

	output, _ = runFIDCommand(t, root, "--json", "status")
	result = decodeReadEnvelope(t, output, "project.status").Result
	ready := requireObject(t, result, "ready")
	assertSummaryValue(t, findSummaryIssue(t, ready, "epics", epic), epicSummary)
	assertSummaryValue(t, findSummaryIssue(t, ready, "tasks", standalone), standaloneSummary)

	output, _ = runFIDCommand(t, root, "--json", "next")
	result = decodeReadEnvelope(t, output, "next.get").Result
	assertSummaryValue(t, requireObject(t, result, "task"), standaloneSummary)
	assertSummaryValue(t, findSummaryIssue(t, result, "queue", task), taskSummary)

	for _, args := range [][]string{{"status"}, {"next", "--explain"}, {"issue", "list"}} {
		output, _ = runFIDCommand(t, root, args...)
		if strings.Contains(output, "Why the ") {
			t.Fatalf("%v printed a summary in text: %s", args, output)
		}
	}
}

func TestEpicShowPlanIncludesCurrentIssueSummaries(t *testing.T) {
	t.Parallel()
	root := clonePristineWorkspace(t)
	_, receipt := runFIDCommand(t, root, "issue", "create", "--kind", "epic", "--title", "Summary plan",
		"--scheduling", "prioritised", "--actor", "human:mark")
	epic := parseCreatedIssueID(t, receipt)
	task := createIssueWithSummary(t, root, "task", "Edited task", "Original summary.", "--epic", epic)
	const updated = "Current task summary."
	runFIDCommand(t, root, "issue", "update", task, "--summary", updated, "--actor", "human:mark")
	const nested = "Nested summary."
	subtask := createIssueWithSummary(t, root, "subtask", "Nested work", nested, "--parent", task)
	_, receipt = runFIDCommand(t, root, "issue", "create", "--kind", "task", "--title", "Unsummarised task",
		"--epic", epic, "--actor", "human:mark")
	unsummarised := parseCreatedIssueID(t, receipt)

	output, _ := runFIDCommand(t, root, "--json", "show", epic)
	result := decodeReadEnvelope(t, output, "issue.show").Result
	for _, entry := range []struct {
		id   string
		want any
	}{{task, updated}, {subtask, nested}, {unsummarised, nil}} {
		assertSummaryValue(t, findSummaryIssue(t, result, "plan", entry.id), entry.want)
	}
}

func assertSummaryValue(t *testing.T, issue map[string]any, want any) {
	t.Helper()
	if got, ok := issue["summary"]; !ok || got != want {
		t.Fatalf("issue %s summary = %v (present %v), want %v", issue["id"], got, ok, want)
	}
}

func findSummaryIssue(t *testing.T, result map[string]any, key, id string) map[string]any {
	t.Helper()
	for _, item := range result[key].([]any) {
		issue := item.(map[string]any)
		if issue["id"] == id {
			return issue
		}
	}
	t.Fatalf("%s does not include %s: %v", key, id, result[key])
	return nil
}

func TestIssueSummaryIdempotencySurvivesRebuild(t *testing.T) {
	t.Parallel()
	root := clonePristineWorkspace(t)
	createArgs := []string{"--json", "issue", "create", "--kind", "task", "--title", "Summary retry",
		"--actor", "human:mark", "--idempotency-key", "create-summary"}
	const original = "Original explanation."
	created, creation := lifecycleResult(t, executeCommandForTest(root, append(createArgs, "--summary", original)...), "issue.create")
	id := requireObject(t, created, "issue")["id"].(string)
	updateArgs := []string{"--json", "issue", "update", id, "--actor", "human:mark",
		"--idempotency-key", "update-summary", "--expected-revision", "1"}
	const latest = "Revised explanation."
	updated, update := lifecycleResult(t, executeCommandForTest(root, append(updateArgs, "--summary", latest)...), "issue.update")
	assertSummaryValue(t, requireObject(t, updated, "issue"), latest)
	const afterUpdate = "Another explanation after the keyed update."
	runFIDCommand(t, root, "issue", "update", id, "--summary", afterUpdate, "--actor", "human:mark")

	before := snapshotWorkspacePersistence(t, root)
	runFIDCommand(t, root, "rebuild")
	assertIssueSummary(t, root, id, afterUpdate)
	for _, test := range []struct {
		operation, original, changed string
		args                         []string
		result                       map[string]any
		event                        any
	}{
		{"issue.create", original, latest, createArgs, created, creation},
		{"issue.update", latest, original, updateArgs, updated, update},
	} {
		retry, event := lifecycleResult(t, executeCommandForTest(root, append(test.args, "--summary", test.original)...), test.operation)
		test.result["replayed"] = true
		if !reflect.DeepEqual(retry, test.result) || !reflect.DeepEqual(event, test.event) {
			t.Fatalf("%s retry = %v/%v, want %v/%v", test.operation, retry, event, test.result, test.event)
		}
		conflict := executeCommandForTest(root, append(test.args, "--summary", test.changed)...)
		if cli.ExitCode(conflict.err) != 4 || conflict.stdout != "" || !strings.Contains(conflict.stderr, `"differing_fields":["--summary"]`) {
			t.Fatalf("changed summary retry = %#v, want idempotency conflict naming --summary", conflict)
		}
		assertJSONFailureCode(t, conflict.stderr, test.operation, "idempotency-conflict")
	}
	if after := snapshotWorkspacePersistence(t, root); !before.equal(after) {
		t.Fatal("summary replay changed the projection or journal")
	}
}

func TestIssueTransitionSummaryReplaysAfterRebuild(t *testing.T) {
	t.Parallel()
	root := clonePristineWorkspace(t)
	parent := transitionParent(t, root)
	_, receipt := runFIDCommand(t, root, "issue", "create", "--kind", "subtask", "--parent", parent,
		"--title", "Transition summary", "--actor", "human:mark")
	id := parseCreatedIssueID(t, receipt)
	transition := []string{"--json", "issue", "transition", id, "--actor", "human:mark"}
	without := append(transition, "--to", "in_progress", "--idempotency-key", "start-without-summary")
	with := append(transition, "--to", "done", "--idempotency-key", "finish-with-summary")
	absent, start := lifecycleResult(t, executeCommandForTest(root, without...), "issue.transition")
	assertNull(t, requireObject(t, absent, "issue"), "summary")
	if bytes.Contains(snapshotWorkspacePersistence(t, root).journalBytes(), []byte(`\"summary\"`)) {
		t.Fatal("transition with no summary added a summary field to the stored receipt")
	}
	const summary = "Explanation at the time of transition."
	runFIDCommand(t, root, "issue", "update", id, "--summary", summary, "--actor", "human:mark")
	present, finish := lifecycleResult(t, executeCommandForTest(root, with...), "issue.transition")
	assertSummaryValue(t, requireObject(t, present, "issue"), summary)
	runFIDCommand(t, root, "issue", "update", id, "--summary", "A later explanation.", "--actor", "human:mark")
	runFIDCommand(t, root, "rebuild")
	for _, test := range []struct {
		args   []string
		result map[string]any
		event  any
	}{{without, absent, start}, {with, present, finish}} {
		retry, event := lifecycleResult(t, executeCommandForTest(root, test.args...), "issue.transition")
		test.result["replayed"] = true
		if !reflect.DeepEqual(retry, test.result) || !reflect.DeepEqual(event, test.event) {
			t.Fatalf("transition retry = %v/%v, want %v/%v", retry, event, test.result, test.event)
		}
	}
}

func TestIssueUpdateClearSummaryBindsRetryRequest(t *testing.T) {
	t.Parallel()
	root := clonePristineWorkspace(t)
	id := createIssueWithSummary(t, root, "task", "Summary clear retry", "An explanation to remove.")
	base := []string{"--json", "issue", "update", id, "--priority", "2", "--actor", "human:mark",
		"--idempotency-key", "clear-summary", "--expected-revision", "1"}
	args := append(base, "--clear-summary")
	first, event := lifecycleResult(t, executeCommandForTest(root, args...), "issue.update")
	assertNull(t, requireObject(t, first, "issue"), "summary")
	before := snapshotWorkspacePersistence(t, root)
	runFIDCommand(t, root, "rebuild")
	assertIssueSummary(t, root, id, nil)
	retried, retryEvent := lifecycleResult(t, executeCommandForTest(root, args...), "issue.update")
	first["replayed"] = true
	if !reflect.DeepEqual(retried, first) || !reflect.DeepEqual(retryEvent, event) {
		t.Fatalf("clear retry = %v/%v, want %v/%v", retried, retryEvent, first, event)
	}
	conflict := executeCommandForTest(root, base...)
	if cli.ExitCode(conflict.err) != 4 || conflict.stdout != "" || !strings.Contains(conflict.stderr, `"differing_fields":["--clear-summary"]`) {
		t.Fatalf("retry without --clear-summary = %#v, want idempotency conflict naming omitted flag", conflict)
	}
	assertJSONFailureCode(t, conflict.stderr, "issue.update", "idempotency-conflict")
	if !before.equal(snapshotWorkspacePersistence(t, root)) {
		t.Fatal("rebuild and retries changed the issue or journal")
	}
}

func TestIssueSummaryFlagValidatesBeforeWorkspace(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	for _, args := range [][]string{
		{"--json", "issue", "create", "--kind", "task", "--title", "No project"},
		{"--json", "issue", "update", "FID-missing"},
	} {
		args = append(args, "--actor", "human:mark", "--summary", "First\nsecond")
		assertSummaryRefusal(t, outside, "issue."+args[2], "summary contains a control character", args)
	}
}
