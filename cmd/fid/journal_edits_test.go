package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
)

func TestJournalEditsCommandWarning(t *testing.T) {
	t.Parallel()
	for _, jsonMode := range []bool{false, true} {
		name := "text"
		if jsonMode {
			name = "json"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := clonePristineWorkspace(t)
			seedIssueListCommandFixture(t, root)
			directory := filepath.Join(config.LedgerDir(root), "journal")
			files, err := filepath.Glob(filepath.Join(directory, "*.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			var changed string
			for _, path := range files {
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				edited := bytes.ReplaceAll(raw, []byte("Phase 4 discovery"), []byte("PHASE 4 discovery"))
				if !bytes.Equal(raw, edited) {
					if err := os.WriteFile(path, edited, 0600); err != nil {
						t.Fatal(err)
					}
					changed = path
					break
				}
			}
			if changed == "" {
				t.Fatal("missing fixture title")
			}
			args := []string{"issue", "list"}
			if jsonMode {
				args = append([]string{"--json"}, args...)
			}
			response := executeCommandForTest(root, args...)
			if response.err != nil {
				t.Fatalf("command: %v; %s", response.err, response.stderr)
			}
			if !strings.Contains(response.stdout, "PHASE 4 discovery") {
				t.Fatalf("stale projection: %s", response.stdout)
			}
			if jsonMode {
				var envelope struct {
					Warnings []string `json:"warnings"`
				}
				if err := json.Unmarshal([]byte(response.stdout), &envelope); err != nil {
					t.Fatal(err)
				}
				if len(envelope.Warnings) != 1 || !strings.Contains(envelope.Warnings[0], changed) {
					t.Fatalf("warnings = %v", envelope.Warnings)
				}
				if response.stderr != "" {
					t.Fatalf("JSON stderr = %s", response.stderr)
				}
			} else if !strings.Contains(response.stderr, changed) || !strings.Contains(response.stderr, "warning") {
				t.Fatalf("stderr = %q, want warning naming %s", response.stderr, changed)
			}
		})
	}
}
