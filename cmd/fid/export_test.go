package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestExportCreateWithoutALedgerReportsProjectNotFound(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name                    string
		jsonMode, missingParent bool
	}{
		{"human", false, false},
		{"json", true, false},
		{"human-missing-parent", false, true},
		{"json-missing-parent", true, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			workspace := gittest.NewWorkspace(t)
			parent := t.TempDir()
			if row.missingParent {
				parent = filepath.Join(parent, "missing")
			}
			archive := filepath.Join(parent, "missing-ledger.zip")
			args := []string{"export", "create", archive}
			if row.jsonMode {
				args = append(args, "--json")
			}
			result := executeCommandForTest(workspace, args...)
			if cli.ExitCode(result.err) != 3 || result.stdout != "" {
				t.Fatalf("export = %#v, want exit 3 without stdout", result)
			}
			if row.jsonMode {
				var envelope struct {
					Operation string      `json:"operation"`
					Error     cli.Failure `json:"error"`
				}
				if err := json.Unmarshal([]byte(result.stderr), &envelope); err != nil {
					t.Fatal(err)
				}
				if envelope.Operation != "export.create" || envelope.Error.Code != cli.CodeProjectNotFound ||
					envelope.Error.Subject == nil || envelope.Error.Subject.ID != workspace {
					t.Fatalf("failure = %+v, want export.create project-not-found for %s", envelope, workspace)
				}
			} else if !strings.Contains(result.stderr, "reason: project-not-found") {
				t.Fatalf("failure = %q, want project-not-found", result.stderr)
			}
			for _, path := range []string{archive, config.LedgerDir(workspace)} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatalf("refusal created %s: %v", path, err)
				}
			}
		})
	}
}

func TestExportImportOutsideRepositoryRefusesBeforeArchivePath(t *testing.T) {
	t.Parallel()
	target := t.TempDir()
	archive := filepath.Join(t.TempDir(), "missing", "recovery.zip")
	result := grammarExecute(target, "--json", "export", "import", archive, "--repository", target, "--idempotency-key", "missing-parent")
	if cli.ExitCode(result.err) != 4 || result.stdout != "" {
		t.Fatalf("expected exit 4 without stdout, got %#v", result)
	}
	assertRepositoryRefusal(t, "export.import", repositoryRefusal{
		message: "fid needs a git repository", reason: "not-a-repository", names: []string{target},
	}, result.stderr)
}

func TestExportImportUnsafeTargetRefusesBeforeArchivePath(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	for _, name := range []string{"missing", "file"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			target := filepath.Join(t.TempDir(), name)
			if name == "file" {
				if err := os.WriteFile(target, []byte("ordinary file"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			archive := filepath.Join(t.TempDir(), "missing-parent", "recovery.zip")
			result := grammarExecute(root, "--json", "export", "import", archive, "--repository", target, "--idempotency-key", "unsafe-target")
			if cli.ExitCode(result.err) != 4 || result.stdout != "" {
				t.Fatalf("expected unsafe target conflict, got %#v", result)
			}
			var envelope struct {
				Error struct {
					Code    string `json:"code"`
					Details struct {
						TargetRoot string `json:"target_root"`
						Reason     string `json:"reason"`
					} `json:"details"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(result.stderr), &envelope); err != nil {
				t.Fatal(err)
			}
			if envelope.Error.Code != "import-target-conflict" || envelope.Error.Details.Reason != "unsafe-path" || envelope.Error.Details.TargetRoot != target {
				t.Fatalf("unexpected import conflict: %s", result.stderr)
			}
		})
	}
}

func TestExportImportBlankArchiveKeepsInputFailure(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	target := filepath.Join(t.TempDir(), "missing")
	result := grammarExecute(root, "--json", "export", "import", "", "--repository", target, "--idempotency-key", "blank-archive")
	if cli.ExitCode(result.err) != 7 || result.stdout != "" || !strings.Contains(result.stderr, `"code":"internal-error"`) {
		t.Fatalf("expected existing import input failure, got %#v", result)
	}
}

func TestExportCreateValidateAndImportUsesClosedTargetConflict(t *testing.T) {
	t.Parallel()
	workspace := clonePristineWorkspace(t)
	archivePath := filepath.Join(t.TempDir(), "fid-export.zip")

	created := executeCommandForTest(workspace, "export", "create", archivePath, "--json")
	if created.err != nil || !strings.Contains(created.stdout, `"operation":"export.create"`) {
		t.Fatalf("export create = %#v, want JSON success", created)
	}
	validated := executeCommandForTest(workspace, "export", "validate", archivePath, "--json")
	if validated.err != nil || !strings.Contains(validated.stdout, `"operation":"export.validate"`) {
		t.Fatalf("export validate = %#v, want JSON success", validated)
	}
	target := gittest.NewWorkspace(t)
	imported := executeCommandForTest(target, "export", "import", archivePath, "--repository", target, "--idempotency-key", "export-test", "--json")
	if imported.err != nil || !strings.Contains(imported.stdout, `"operation":"export.import"`) || !strings.Contains(imported.stdout, `"event":null`) {
		t.Fatalf("export import = %#v, want JSON success with null Event", imported)
	}
	conflict := executeCommandForTest(target, "export", "import", archivePath, "--repository", target, "--idempotency-key", "different-key", "--json")
	if conflict.err == nil || conflict.stdout != "" || !strings.Contains(conflict.stderr, `"code":"import-target-conflict"`) || !strings.Contains(conflict.stderr, `"category":"conflict"`) || !strings.Contains(conflict.stderr, `"retryable":false`) || !strings.Contains(conflict.stderr, `"reason":"different-import"`) {
		t.Fatalf("export import target conflict = %#v, want closed non-retryable conflict", conflict)
	}
}

func TestExportValidateRendersInvalidArchiveChecks(t *testing.T) {
	t.Parallel()
	for _, namedEntry := range []bool{false, true} {
		t.Run(fmt.Sprint(namedEntry), func(t *testing.T) {
			archivePath := filepath.Join(t.TempDir(), "invalid.zip")
			data := []byte("not a ZIP")
			if namedEntry {
				var buffer bytes.Buffer
				writer := zip.NewWriter(&buffer)
				entry, err := writer.Create("manifest.json")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := entry.Write([]byte("{}")); err != nil {
					t.Fatal(err)
				}
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
				data = buffer.Bytes()
			}
			if err := os.WriteFile(archivePath, data, 0o600); err != nil {
				t.Fatal(err)
			}
			result := executeCommandForTest(t.TempDir(), "export", "validate", archivePath, "--json")
			var payload map[string]any
			if result.err == nil || result.stdout != "" || json.Unmarshal([]byte(result.stderr), &payload) != nil {
				t.Fatalf("invalid archive did not render its JSON failure: %#v", result)
			}
			failure := payload["error"].(map[string]any)
			if failure["code"] != "archive-invalid" {
				t.Fatalf("failure=%v", failure)
			}
			checks := failure["details"].(map[string]any)["checks"].([]any)
			entry := checks[0].(map[string]any)["entry"]
			if namedEntry && entry != "manifest.json" || !namedEntry && entry != nil {
				t.Fatalf("entry=%v", entry)
			}
			human := executeCommandForTest(t.TempDir(), "export", "validate", archivePath)
			if cli.ExitCode(human.err) != 6 || human.stdout != "" || !strings.HasPrefix(human.stderr, "✗ error: export archive is invalid\n") {
				t.Fatalf("invalid archive human refusal = %#v", human)
			}
			for _, item := range checks {
				check := item.(map[string]any)
				for _, key := range []string{"code", "entry"} {
					if value, ok := check[key].(string); ok && !strings.Contains(strings.Join(strings.Fields(human.stderr), " "), cli.EscapeControlText(value)) {
						t.Fatalf("human refusal omitted JSON check %s=%q: %q", key, value, human.stderr)
					}
				}
			}
		})
	}
}
