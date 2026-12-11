package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/migrations"
)

func TestFreshReadsParseNoAppliedLine(t *testing.T) {
	t.Parallel()
	// The direct rebuild must use the same cache identity as CLI discovery.
	root := gittest.ResolvedPath(t, clonePristineWorkspace(t))
	seedIssueListCommandFixture(t, root)
	anchor := executeCommandForTest(root, "issue", "create", "--kind", "task", "--title", "Checkpoint anchor", "--actor", "agent:builder", "--idempotency-key", "anchor")
	if anchor.err != nil {
		t.Fatalf("anchor: %v; %s", anchor.err, anchor.stderr)
	}
	paths := config.WorkspacePathsForRoot(root)
	files, err := filepath.Glob(filepath.Join(paths.JournalDir, "*.jsonl"))
	if err != nil || len(files) == 0 {
		t.Fatalf("journal files: %v/%v", files, err)
	}
	old := time.Now().Add(-time.Hour)
	for _, path := range files {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := journal.RebuildWorkspace(root, migrations.FS); err != nil {
		t.Fatal(err)
	}
	path := files[0]
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Leave the initialization Event (backup age) and checkpoint intact.
	lineStart := bytes.IndexByte(raw, '\n') + 1
	if lineStart <= 0 {
		t.Fatal("missing second applied line")
	}
	raw[lineStart] = '!'
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"status"},
		{"issue", "create", "--kind", "task", "--title", "Fresh write", "--actor", "agent:builder", "--idempotency-key", "fresh-write"},
	} {
		got := executeCommandForTest(root, args...)
		if got.err != nil {
			t.Fatalf("%v parsed applied history: %v; %s", args, got.err, got.stderr)
		}
	}
	response := journalVerifyFailure(t, root)
	first := response["errors"].([]any)[0].(map[string]any)
	if first["entity_id"] != filepath.ToSlash(path)+":2" {
		t.Fatalf("maintenance finding = %#v", first)
	}
}

// This opt-in helper creates the ledger for manual before/after measurements.
// It asserts fixture size, never elapsed time. The destination must be temporary.
func TestFreshReadsSpeedFixture(t *testing.T) {
	t.Parallel()
	root := os.Getenv("FID_FRESH_READS_FIXTURE")
	if root == "" {
		t.Skip("set FID_FRESH_READS_FIXTURE to a temporary directory to build the speed fixture")
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	temporary, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(temporary, resolved)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		t.Fatal("speed fixture destination must be within the temporary directory")
	}
	entries, err := os.ReadDir(resolved)
	if err != nil || len(entries) != 0 {
		t.Fatal("speed fixture destination must be an empty temporary directory")
	}
	clonePristineWorkspaceInto(t, root)
	seedIssueListCommandFixture(t, root)
	var payload bytes.Buffer
	for i := 1; i <= 4000; i++ {
		event := journal.Event{EventSchema: journal.EventSchemaV1,
			EventID: fmt.Sprintf("EVT-speed%06d", i), EventType: "label.seeded",
			OccurredAt: time.Now().UTC(),
			Actor:      journal.Actor{Role: "human"},
			Command:    journal.Command{Argv: []string{"fid", "seed"}, CWD: ".", FIDVersion: "test"},
			Effects:    []journal.Effect{{Op: "insert", Table: "labels", PK: map[string]any{"name": fmt.Sprintf("speed-%04d", i)}, Values: map[string]any{"description": string(bytes.Repeat([]byte("x"), 1700))}}}}
		line, err := journal.MarshalCanonicalJSON(event)
		if err != nil {
			t.Fatal(err)
		}
		payload.Write(line)
		payload.WriteByte('\n')
	}
	path := filepath.Join(config.WorkspacePathsForRoot(root).JournalDir, time.Now().UTC().Format("2006-01-02")+".jsonl")
	existing, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(existing, payload.Bytes()...), 0600); err != nil {
		t.Fatal(err)
	}
	stats, err := journal.RebuildWorkspace(root, migrations.FS)
	if err != nil || stats.EventsReplayed < 4000 {
		t.Fatalf("speed fixture = %+v/%v", stats, err)
	}
	t.Logf("speed fixture: %d Events at %s; show FID-task01", stats.EventsReplayed, root)
}
