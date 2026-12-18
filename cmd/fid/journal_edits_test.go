package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestJournalEditsCommandWarning(t *testing.T) {
	t.Parallel()
	for _, malformed := range []bool{false, true} {
		for _, jsonMode := range []bool{false, true} {
			name := "text"
			if jsonMode {
				name = "json"
			}
			if malformed {
				name += " malformed"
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
						if malformed {
							edited = append([]byte("{broken}\n"), raw...)
						}
						if err := os.WriteFile(path, edited, 0600); err != nil {
							t.Fatal(err)
						}
						changed = gittest.ResolvedPath(t, path)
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
				if response.err != nil && !malformed {
					t.Fatalf("command: %v; %s", response.err, response.stderr)
				}
				if malformed && response.err == nil {
					t.Fatal("malformed edit accepted")
				}
				if !malformed && !strings.Contains(response.stdout, "PHASE 4 discovery") {
					t.Fatalf("stale projection: %s", response.stdout)
				}
				if jsonMode {
					var envelope struct {
						Warnings []string `json:"warnings"`
					}
					if err := json.Unmarshal([]byte(response.stdout+response.stderr), &envelope); err != nil {
						t.Fatal(err)
					}
					if len(envelope.Warnings) != 1 || !strings.Contains(envelope.Warnings[0], changed) {
						t.Fatalf("warnings = %v", envelope.Warnings)
					}
					if response.stderr != "" && !malformed {
						t.Fatalf("JSON stderr = %s", response.stderr)
					}
				} else if !strings.Contains(response.stderr, houseFailureText("warning: applied journal file "+changed+" changed; rebuilding projection\n", changed)) {
					t.Fatalf("stderr = %q, want warning naming %s", response.stderr, changed)
				}
			})
		}
	}
}
