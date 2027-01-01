//go:build fid_epic_rehearsal

package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
)

func assertImportedOrdinaryClaim(t *testing.T, archive, task string) {
	t.Helper()
	imported := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(imported, "--json", "export", "import", archive, "--repository", imported, "--idempotency-key", "import-later-claim"), "export.import")
	shown, _ := lifecycleResult(t, executeCommandForTest(imported, "--json", "show", task), "issue.show")
	if shown["target"] != nil || shown["issue"].(map[string]any)["status"] != "done" {
		t.Fatalf("ordinary work changed after import: %v", shown)
	}
}

// Change only the projection profile; the journal and its digests must
// survive validation and import regardless of that older archive profile.
func archiveWithProjectionSchema(t *testing.T, archive string, schema int) string {
	t.Helper()
	raw, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	members := exportMembersForBackup(t, raw)
	var manifest map[string]json.RawMessage
	if err := json.Unmarshal(members["manifest.json"], &manifest); err != nil {
		t.Fatal(err)
	}
	manifest["projection_schema"] = json.RawMessage(strconv.Itoa(schema))
	members["manifest.json"], err = json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	return writeTargetArchive(t, members)
}

func writeTargetArchive(t *testing.T, members map[string][]byte) string {
	t.Helper()
	var names []string
	for name := range members {
		names = append(names, name)
	}
	slices.Sort(names)
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, name := range names {
		member, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := member.Write(members[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	result := filepath.Join(t.TempDir(), "historical.zip")
	if err := os.WriteFile(result, buffer.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return result
}

// Older rehearsals lacked task targets, or recorded the task comparison
// against the default branch. Keep the archive hashes valid so only semantic
// admission can reject the old run.
func TestPreApprovalRehearsalRejectsEarlierArchive(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		version any
	}{{"unversioned", nil}, {"default-comparison", 1}, {"before-judge-return", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertEarlierArchiveRefused(t, tc.version)
		})
	}
}

func assertEarlierArchiveRefused(t *testing.T, version any) {
	t.Helper()
	f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	approveWithdrawalTestRun(t, f, epic)
	archive, _ := exportForTest(t, f.workspace)
	members := exportMembersForBackup(t, archive)
	var manifest map[string]any
	if err := json.Unmarshal(members["manifest.json"], &manifest); err != nil {
		t.Fatal(err)
	}
	const path = "journal/00000001.jsonl"
	lines := splitJournalLines(members[path])
	last := len(lines) - 1
	if last < 0 {
		t.Fatal("empty archive journal")
	}
	var event journal.Event
	if err := json.Unmarshal([]byte(lines[last]), &event); err != nil || event.EventType != "epic.pre-approve" {
		t.Fatalf("archive should end with pre-approval: %s, %v", event.EventType, err)
	}
	var record map[string]any
	if err := json.Unmarshal([]byte(event.Effects[0].Values["record_json"].(string)), &record); err != nil {
		t.Fatal(err)
	}
	if version == nil {
		delete(record, "version")
	} else {
		record["version"] = version
	}
	event.Effects[0].Values["record_json"] = mergeAdmissionJSON(t, record)
	lines[last] = mergeAdmissionJSON(t, event)
	members[path] = []byte(strings.Join(lines, "\n") + "\n")
	hash, err := journal.HashEvent(event)
	if err != nil {
		t.Fatal(err)
	}
	manifest["terminal_event_hash"] = hash
	for _, raw := range manifest["entries"].([]any) {
		entry := raw.(map[string]any)
		if entry["path"] == path {
			entry["size_bytes"] = len(members[path])
			entry["digest"] = fmt.Sprintf("sha256:%x", sha256.Sum256(members[path]))
		}
	}
	for _, schema := range []int{58, int(manifest["projection_schema"].(float64))} {
		manifest["projection_schema"] = schema
		members["manifest.json"] = []byte(mergeAdmissionJSON(t, manifest))
		old := writeTargetArchive(t, members)
		imported := *f
		imported.workspace = gittest.NewWorkspace(t)
		for _, refusal := range []struct {
			operation string
			result    commandExecutionResult
		}{
			{"export.validate", f.run("--json", "export", "validate", old)},
			{"export.import", imported.run("--json", "export", "import", old, "--repository", imported.workspace, "--idempotency-key", "import-older-run")},
		} {
			if refusal.result.err == nil || !strings.Contains(refusal.result.stderr, "earlier rehearsal build") {
				t.Fatalf("schema %d %s did not identify the earlier rehearsal: %#v", schema, refusal.operation, refusal.result)
			}
			assertJSONFailureCode(t, refusal.result.stderr, refusal.operation, "archive-invalid")
		}
		if _, err := os.Stat(config.LedgerDir(imported.workspace)); !os.IsNotExist(err) {
			t.Fatalf("refused import installed a ledger: %v", err)
		}
	}
}
