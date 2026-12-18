package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestProjectionFailures(t *testing.T) {
	t.Parallel()
	for name, fixture := range map[string]string{"legacy": "conflicting-precondition.jsonl", "SQL": "projection-failure.jsonl", "current": "current-prior-conflict.jsonl"} {
		for _, command := range []string{"rebuild", "status"} {
			t.Run(name+"/"+command, func(t *testing.T) {
				t.Parallel()
				workspace := gittest.NewWorkspace(t)
				runInitCommand(t, workspace, "init")
				path := latestJournalPath(t, workspace)
				data, err := os.ReadFile(commandFixturePath(t, fixture))
				if err != nil {
					t.Fatal(err)
				}
				if command == "status" {
					// Apply the valid prefix first, so status takes incremental
					// catch-up from a real checkpoint in the same file.
					prefix := data[:bytes.IndexByte(data, '\n')+1]
					if err := os.WriteFile(path, prefix, 0600); err != nil {
						t.Fatal(err)
					}
					runFIDCommand(t, workspace, "rebuild")
				}
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				line := 2
				if fixture == "current-prior-conflict.jsonl" {
					line = 4
				}
				assertProjectionFailure(t, workspace, []string{command}, "EVT-20260605-000002", filepath.ToSlash(gittest.ResolvedPath(t, path)), line)
			})
		}
	}
}

func assertProjectionFailure(t *testing.T, workspace string, args []string, event, file string, line int) {
	t.Helper()
	result := executeCommandForTest(workspace, append([]string{"--json"}, args...)...)
	if cli.ExitCode(result.err) != 6 || result.stdout != "" {
		t.Fatalf("JSON result = %#v, want integrity exit 6", result)
	}
	var failure struct {
		Contract string      `json:"contract_version"`
		Error    cli.Failure `json:"error"`
	}
	if err := json.Unmarshal([]byte(result.stderr), &failure); err != nil {
		t.Fatal(err)
	}
	if failure.Contract != "fid-cli.v2" || failure.Error.Code != "projection-failed" || failure.Error.Category != cli.CategoryIntegrity || failure.Error.Retryable || failure.Error.Subject != nil {
		t.Fatalf("failure = %+v, want nonretryable projection-failed", failure)
	}
	assertNestedEnvelopeKeySet(t, []byte(result.stderr), "error.details", []string{"event_id", "journal_file", "line"})
	details := failure.Error.Details
	if details["event_id"] != event || details["journal_file"] != file || details["line"] != float64(line) {
		t.Fatalf("details = %v, want Event %s at %s:%d", details, event, file, line)
	}
	text := executeCommandForTest(workspace, args...)
	if cli.ExitCode(text.err) != 6 || text.stdout != "" {
		t.Fatalf("human result = %#v, want integrity exit 6", text)
	}
	for _, want := range []string{houseFailureText("error: projection failed\n"), "reason: projection-failed;", "event_id=" + event, "journal_file=" + file, fmt.Sprintf("line=%d", line)} {
		if !strings.Contains(text.stderr, want) {
			t.Errorf("human stderr = %q, want %q", text.stderr, want)
		}
	}
}
