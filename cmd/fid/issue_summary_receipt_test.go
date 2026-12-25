package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/journal"
)

func TestIssueMutationRetryRejectsMalformedSummary(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, command, field, rule string
		value                      any
	}{
		{"update snapshot", "update", "summary", "control character", "First\nSecond"},
		{"transition snapshot", "transition", "summary", "500 characters", strings.Repeat("界", 501)},
		{"update change from", "update", "From", "trimmed", " Original explanation. "},
		{"update change to", "update", "To", "text", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f, args := issueSummaryReceiptFixture(t, test.command, "Original explanation.", "--summary", "Revised explanation.")
			mutateStoredRetry(t, f, "summary-receipt", func(receipt map[string]any) {
				if test.field == "summary" {
					requireObject(t, receipt, "issue")[test.field] = test.value
					return
				}
				receipt["changes"].([]any)[0].(map[string]any)[test.field] = test.value
			})
			assertMalformedRetryRefused(t, f, args, test.rule)
		})
	}
}

func TestIssueUpdateReceiptJSONKeys(t *testing.T) {
	t.Parallel()
	const summary = "Original explanation."
	for _, test := range []struct {
		name, prior, field, refusal string
		value                       any
	}{
		{"summary alias", summary, "Summary", `duplicate key "summary"`, "First\nSecond"},
		{"id alias without summary", "", "ID", `duplicate key "id"`, "FID-conflicting"},
		{"case-sensitive nested map", summary, "extra", "", map[string]any{"key": 1, "Key": 2}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f, args := issueSummaryReceiptFixture(t, "update", test.prior, "--priority", "2")
			edit := func(receipt map[string]any) {
				requireObject(t, receipt, "issue")[test.field] = test.value
			}
			if test.refusal != "" {
				mutateStoredRetry(t, f, "summary-receipt", edit)
				assertMalformedRetryRefused(t, f, args, "duplicate key")
				editSummaryJournalReceipt(t, f.workspace, edit)
				assertIssueReceiptRebuildRefused(t, f, cli.CodeJournalReplayStopped, test.refusal)
				return
			}
			editSummaryJournalReceipt(t, f.workspace, edit)
			if got := f.run("--json", "rebuild"); got.err != nil {
				t.Fatalf("rebuild with case-sensitive map keys: %v", got.err)
			}
			result, _ := lifecycleResult(t, f.run(args...), "issue.update")
			if result["replayed"] != true || requireObject(t, result, "issue")["summary"] != summary {
				t.Fatalf("update retry = %v, want replay with summary %q", result, summary)
			}
		})
	}
}

func TestRebuildRejectsInconsistentIssueSummaryReceipts(t *testing.T) {
	t.Parallel()
	const original = "Original explanation."
	const revised = "Revised explanation."
	const different = "Different explanation."
	set := []string{"--summary", revised}
	clear := []string{"--clear-summary"}
	priority := []string{"--priority", "2"}
	for _, test := range []struct {
		name, command, prior, edit, rule string
		flags                            []string
		value                            any
	}{
		{"update malformed", "update", original, "snapshot", "control character", set, "First\nSecond"},
		{"update changed", "update", original, "snapshot", "summary does not match", set, different},
		{"update unchanged", "update", original, "snapshot", "summary does not match", priority, nil},
		{"update clear", "update", original, "snapshot", "summary does not match", clear, original},
		{"transition malformed", "transition", original, "snapshot", "control character", nil, "First\nSecond"},
		{"transition different", "transition", original, "snapshot", "summary does not match", nil, different},
		{"transition missing", "transition", original, "snapshot", "summary does not match", nil, nil},
		{"transition invented", "transition", "", "snapshot", "summary does not match", nil, different},
		{"change from", "update", original, "From", "summary change does not match", set, different},
		{"change to", "update", original, "To", "summary change does not match", set, different},
		{"change clear to", "update", original, "To", "summary change does not match", clear, different},
		{"change missing", "update", "", "missing", "summary change is missing", set, nil},
		{"change duplicate", "update", original, "duplicate", "duplicate summary change", set, nil},
		{"change invented", "update", original, "invented", "unexpected summary change", priority, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f, _ := issueSummaryReceiptFixture(t, test.command, test.prior, test.flags...)
			editSummaryJournalReceipt(t, f.workspace, func(receipt map[string]any) {
				switch test.edit {
				case "snapshot":
					issue := requireObject(t, receipt, "issue")
					if test.value == nil {
						delete(issue, "summary")
					} else {
						issue["summary"] = test.value
					}
				case "missing":
					receipt["changes"] = []any{}
				case "invented":
					changes := receipt["changes"].([]any)
					receipt["changes"] = append(changes, map[string]any{"Field": "summary", "From": original, "To": original})
				case "duplicate":
					changes := receipt["changes"].([]any)
					receipt["changes"] = append(changes, changes[0])
				default:
					receipt["changes"].([]any)[0].(map[string]any)[test.edit] = test.value
				}
			})
			assertIssueReceiptRebuildRefused(t, f, cli.CodeProjectionFailed, test.rule)
		})
	}
}

func assertIssueReceiptRebuildRefused(t *testing.T, f *statusFixture, code cli.Code, rule string) {
	t.Helper()
	before := snapshotWorkspacePersistence(t, f.workspace)
	got := f.run("--json", "rebuild")
	var refusal *cli.FailureError
	if !errors.As(got.err, &refusal) || refusal.Code != code ||
		got.stdout != "" || !strings.Contains(got.err.Error(), rule) {
		t.Fatalf("rebuild error = %v, stdout = %q, want %s containing %q", got.err, got.stdout, code, rule)
	}
	if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
		t.Fatal("refused rebuild changed the projection or journal")
	}
}

func issueSummaryReceiptFixture(t *testing.T, command, summary string, flags ...string) (*statusFixture, []string) {
	t.Helper()
	f := newJournalStatusFixture(t)
	create := []string{"--json", "issue", "create", "--title", "Summary receipt", "--actor", "human:mark", "--idempotency-key", "create-issue"}
	if command == "transition" {
		parent, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Parent",
			"--actor", "human:mark", "--idempotency-key", "create-parent"), "issue.create")
		create = append(create, "--kind", "subtask", "--parent", requireObject(t, parent, "issue")["id"].(string))
		flags = []string{"--to", "in_progress"}
	} else {
		create = append(create, "--kind", "task")
	}
	if summary != "" {
		create = append(create, "--summary", summary)
	}
	created, _ := lifecycleResult(t, f.run(create...), "issue.create")
	id := requireObject(t, created, "issue")["id"].(string)
	args := append([]string{"--json", "issue", command, id, "--actor", "human:mark", "--idempotency-key", "summary-receipt"}, flags...)
	lifecycleResult(t, f.run(args...), "issue."+command)
	return f, args
}

func editSummaryJournalReceipt(t *testing.T, workspace string, edit func(map[string]any)) {
	t.Helper()
	for _, path := range mustJournalPaths(t, workspace) {
		raw := mustReadCommandFile(t, path)
		for _, line := range splitJournalLines(raw) {
			var event journal.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			if event.Idempotency == nil || event.Idempotency.Key != "summary-receipt" {
				continue
			}
			for _, effect := range event.Effects {
				if effect.Table != "idempotency_results" {
					continue
				}
				var receipt map[string]any
				if err := json.Unmarshal([]byte(effect.Values["result_json"].(string)), &receipt); err != nil {
					t.Fatal(err)
				}
				edit(receipt)
				payload, err := journal.MarshalCanonicalJSON(receipt)
				if err != nil {
					t.Fatal(err)
				}
				effect.Values["result_json"] = string(payload)
				edited, err := journal.MarshalCanonicalJSON(event)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, bytes.Replace(raw, []byte(line), edited, 1), 0o600); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
	}
	t.Fatal("missing summary receipt in journal")
}
