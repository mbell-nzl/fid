//go:build fid_epic_rehearsal

package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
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
