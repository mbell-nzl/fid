package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
)

func TestIssueUpdateClearsOptionalFields(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		flag, field, otherField string
		previous, otherValue    any
	}{
		{"--clear-priority", "priority", "spec_md_path", float64(0), "docs/spec.md"},
		{"--clear-spec-md", "spec_md_path", "priority", "docs/spec.md", float64(0)},
	} {
		t.Run(test.field, func(t *testing.T) {
			t.Parallel()
			workspace, id := issueWithSpecAndPriority(t)
			before := startEventCount(t, workspace)
			args := []string{"--json", "issue", "update", id, test.flag, "--actor", "agent:developer"}
			result, event := lifecycleResult(t, executeCommandForTest(workspace,
				append(args, "--idempotency-key", "first-clear")...), "issue.update")
			want := []any{map[string]any{"field": test.field, "from": test.previous, "to": nil}}
			if !reflect.DeepEqual(result["changes"], want) || event == nil || startEventCount(t, workspace) != before+1 {
				t.Fatalf("update = %v, event = %v, want one new event with changes %v", result, event, want)
			}
			cleared := mustGetIssueJSON(t, workspace, id)
			var issue map[string]any
			if err := json.Unmarshal([]byte(cleared), &issue); err != nil {
				t.Fatal(err)
			}
			if value, present := issue[test.field]; !present || value != nil || issue[test.otherField] != test.otherValue || issue["revision"] != float64(2) {
				t.Fatalf("issue = %v, want %s null, %s %v and revision 2", issue, test.field, test.otherField, test.otherValue)
			}

			second := executeCommandForTest(workspace, append(args, "--idempotency-key", "second-clear")...)
			if cli.ExitCode(second.err) != 2 || second.stdout != "" {
				t.Fatalf("second %s returned error %v, stdout %q and stderr %q, want exit 2 and empty stdout", test.flag, second.err, second.stdout, second.stderr)
			}
			assertJSONFailureCode(t, second.stderr, "issue.update", "invalid-argument")
			if mustGetIssueJSON(t, workspace, id) != cleared {
				t.Fatal("refused second clear changed the issue")
			}
			if got := startEventCount(t, workspace); got != before+1 {
				t.Fatalf("journal has %d events after a refused second clear, want %d", got, before+1)
			}
		})
	}
}

func TestIssueUpdateRefusesSetAndClearOfSameField(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ clear, set, value string }{
		{"--clear-priority", "--priority", "1"},
		{"--clear-spec-md", "--spec-md", "docs/other.md"},
	} {
		t.Run(test.clear, func(t *testing.T) {
			t.Parallel()
			workspace, id := issueWithSpecAndPriority(t)
			before := mustGetIssueJSON(t, workspace, id)
			events := startEventCount(t, workspace)
			result := executeCommandForTest(workspace, "--json", "issue", "update", id,
				test.clear, test.set, test.value, "--actor", "agent:developer")
			if cli.ExitCode(result.err) != 2 || result.stdout != "" || !strings.Contains(result.stderr, test.clear+" and "+test.set+" are mutually exclusive") {
				t.Fatalf("update = %#v, want conflict between %s and %s", result, test.clear, test.set)
			}
			assertJSONFailureCode(t, result.stderr, "issue.update", "invalid-argument")
			if mustGetIssueJSON(t, workspace, id) != before || startEventCount(t, workspace) != events {
				t.Fatal("refused update changed the issue or journal")
			}
		})
	}
}

func TestIssueUpdateClearReplaysAfterRebuild(t *testing.T) {
	t.Parallel()
	workspace, id := issueWithSpecAndPriority(t)
	base := []string{"--json", "issue", "update", id, "--actor", "agent:developer",
		"--idempotency-key", "clear-fields", "--expected-revision", "1"}
	args := append(base, "--clear-priority", "--clear-spec-md")
	first, event := lifecycleResult(t, executeCommandForTest(workspace, args...), "issue.update")
	want := []any{
		map[string]any{"field": "priority", "from": float64(0), "to": nil},
		map[string]any{"field": "spec_md_path", "from": "docs/spec.md", "to": nil},
	}
	if first["replayed"] != false || !reflect.DeepEqual(first["changes"], want) || event == nil {
		t.Fatalf("first update = %v, event = %v, want both clears recorded", first, event)
	}
	before := mustGetIssueJSON(t, workspace, id)
	events := startEventCount(t, workspace)
	runFIDCommand(t, workspace, "rebuild")
	retried, retryEvent := lifecycleResult(t, executeCommandForTest(workspace, args...), "issue.update")
	first["replayed"] = true
	if !reflect.DeepEqual(retried, first) || !reflect.DeepEqual(retryEvent, event) {
		t.Fatalf("retry = %v/%v, want %v/%v", retried, retryEvent, first, event)
	}
	for _, test := range []struct{ kept, omitted string }{
		{"--clear-priority", "--clear-spec-md"},
		{"--clear-spec-md", "--clear-priority"},
	} {
		conflict := executeCommandForTest(workspace, append(base, test.kept)...)
		if cli.ExitCode(conflict.err) != 4 || conflict.stdout != "" || !strings.Contains(conflict.stderr, `"differing_fields":["`+test.omitted+`"]`) {
			t.Fatalf("retry without %s = %#v, want idempotency conflict naming omitted flag", test.omitted, conflict)
		}
		assertJSONFailureCode(t, conflict.stderr, "issue.update", "idempotency-conflict")
	}
	if mustGetIssueJSON(t, workspace, id) != before || startEventCount(t, workspace) != events {
		t.Fatal("rebuild and retries changed the issue or journal")
	}
}

func issueWithSpecAndPriority(t *testing.T) (string, string) {
	t.Helper()
	workspace := clonePristineWorkspace(t)
	_, receipt := runFIDCommand(t, workspace, "issue", "create", "--kind", "task", "--title", "Optional fields",
		"--spec-md", "docs/spec.md", "--priority", "0", "--actor", "agent:developer")
	return workspace, parseCreatedIssueID(t, receipt)
}
