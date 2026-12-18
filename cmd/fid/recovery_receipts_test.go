package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/backup"
	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/export"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/spf13/cobra"
)

func TestRecoveryExportReceipts(t *testing.T) {
	t.Parallel()
	workspace := clonePristineWorkspace(t)
	directory := filepath.Join(t.TempDir(), "a long archive directory with spaces")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(directory, "recovery.zip")
	created := executeCommandForTest(workspace, "export", "create", archive)
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	assertRecoveryReceipt(t, created, "✓ Created export "+archive+" · digest sha256:"+hex.EncodeToString(digest[:]), archive)
	validated := executeCommandForTest(workspace, "export", "validate", archive)
	assertRecoveryReceipt(t, validated, "✓ Validated export "+archive+" · status valid", archive)
	identity, err := config.ReadProjectIdentity(workspace)
	if err != nil {
		t.Fatal(err)
	}
	target := gittest.NewWorkspace(t)
	args := []string{"export", "import", archive, "--repository", target, "--idempotency-key", "receipt-import"}
	for range 2 {
		imported := executeCommandForTest(target, args...)
		assertRecoveryReceipt(t, imported, "✓ Imported "+identity+" · repository "+gittest.ResolvedPath(t, target), target)
	}
}

func assertRecoveryReceipt(t *testing.T, got commandExecutionResult, want string, references ...string) {
	t.Helper()
	if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(got.stdout), " ") != want {
		t.Fatalf("receipt = %#v, want %q on stdout", got, want)
	}
	for _, reference := range references {
		if !strings.Contains(got.stdout, reference) {
			t.Fatalf("receipt split reference %q: %q", reference, got.stdout)
		}
	}
	if strings.ContainsRune(got.stdout, '\x1b') || strings.Contains(got.stdout, "…") || !strings.HasSuffix(got.stdout, "\n") {
		t.Fatalf("receipt must be plain, complete and newline terminated: %q", got.stdout)
	}
}

func TestRecoveryReceiptsKeepFullReferencesAndEscapeControls(t *testing.T) {
	t.Parallel()
	projectID, commit := "project-"+strings.Repeat("a", 32), strings.Repeat("b", 40)
	path := "/long ledger directory with spaces/" + strings.Repeat("segment/", 12) + "ledger\n\x1b[2J"
	for _, test := range []struct {
		name   string
		render func(*cobra.Command) error
		want   string
	}{
		{"pushed", func(cmd *cobra.Command) error {
			return renderBackupSuccess(cmd, backup.Record{ProjectID: &projectID, Commit: &commit, Outcome: backup.OutcomePushed}, "/record")
		}, "✓ Pushed backup " + projectID + "/ · commit " + commit},
		{"unchanged", func(cmd *cobra.Command) error {
			return renderBackupSuccess(cmd, backup.Record{ProjectID: &projectID, Commit: &commit, Outcome: backup.OutcomeUnchanged}, "/record")
		}, "✓ Kept backup " + projectID + "/ · unchanged at commit " + commit},
		{"restored", func(cmd *cobra.Command) error {
			return renderRestoreSuccess(cmd, backup.Restored{ProjectID: projectID, Commit: commit}, path)
		}, "✓ Restored " + projectID + "/ · commit " + commit + " · ledger " + cli.EscapeControlText(path) + "/"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			cmd := newRootCommandAt(t.TempDir())
			var out, diagnostics bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&diagnostics)
			cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
				screen: func(_ io.Writer) *display.Screen { return nil },
			}))
			err := test.render(cmd)
			assertRecoveryReceipt(t, commandExecutionResult{stdout: out.String(), stderr: diagnostics.String(), err: err}, test.want, projectID, commit)
			if test.name == "restored" && !strings.Contains(out.String(), cli.EscapeControlText(path)+"/") {
				t.Fatalf("ledger path split or cut: %q", out.String())
			}
		})
	}
}

func TestRecoveryArchiveFailureKeepsEveryCheck(t *testing.T) {
	t.Parallel()
	entry := "journal/long entry with spaces/" + strings.Repeat("segment/", 12) + "event\n.jsonl"
	invalid := &export.InvalidArchiveError{ArchivePath: "/archive with spaces/recovery.zip", Checks: []export.Check{
		{Code: "member-digest-mismatch", Entry: &entry, Detail: "expected sha256:" + strings.Repeat("a", 64) + "; got sha256:" + strings.Repeat("b", 64)},
		{Code: "manifest-invalid", Detail: "invalid\nmanifest\x1b[2J"},
		{Code: "schema-unsupported", Entry: &entry, Detail: "unsupported event family claim.released"},
	}}
	for _, operation := range []string{"export.create", "export.import", "export.validate", "project.restore"} {
		t.Run(operation, func(t *testing.T) {
			t.Parallel()
			cmd := newRootCommandAt(t.TempDir())
			var out, diagnostics bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&diagnostics)
			var err error
			if operation == "project.restore" {
				err = renderRestoreFailure(cmd, "/repository", &backup.Error{Kind: backup.KindArchiveInvalid, Path: invalid.ArchivePath, Message: "export archive is invalid", Err: invalid})
			} else {
				err = renderExportError(cmd, operation, invalid.ArchivePath, invalid)
			}
			text := diagnostics.String()
			if cli.ExitCode(err) != 6 || out.Len() != 0 || !strings.HasPrefix(text, "✗ error: export archive is invalid\n") {
				t.Fatalf("refusal = %v, stdout=%q, stderr=%q", err, out.String(), text)
			}
			for _, check := range invalid.Checks {
				if !strings.Contains(text, "check: "+check.Code) {
					t.Fatalf("refusal omitted check code %q: %q", check.Code, text)
				}
				if strings.Contains(strings.Join(strings.Fields(text), " "), cli.EscapeControlText(check.Detail)) {
					t.Fatalf("refusal exposed recorded detail %q: %q", check.Detail, text)
				}
			}
			if !strings.Contains(text, cli.EscapeControlText(entry)) || strings.ContainsRune(text, '\x1b') {
				t.Fatalf("unsafe or split entry: %q", text)
			}
		})
	}
}

func TestRecoveryArchiveJSONKeepsRecordedDetails(t *testing.T) {
	t.Parallel()
	entry := "journal/entry with spaces.jsonl"
	checks := []export.Check{
		{Code: "schema-unsupported", Entry: &entry, Detail: "unsupported event family claim.released"},
		{Code: "manifest-invalid", Detail: "invalid\nmanifest\x1b[2J"},
	}
	invalid := &export.InvalidArchiveError{ArchivePath: "/archive.zip", Checks: checks}
	for _, operation := range []string{"export.create", "export.import", "export.validate", "project.restore"} {
		t.Run(operation, func(t *testing.T) {
			t.Parallel()
			cmd := newRootCommandAt(t.TempDir())
			if err := cmd.PersistentFlags().Set("json", "true"); err != nil {
				t.Fatal(err)
			}
			var out, diagnostics bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&diagnostics)
			var err error
			if operation == "project.restore" {
				err = renderRestoreFailure(cmd, "/repository", &backup.Error{Kind: backup.KindArchiveInvalid, Path: invalid.ArchivePath, Message: "export archive is invalid", Err: invalid})
			} else {
				err = renderExportError(cmd, operation, invalid.ArchivePath, invalid)
			}
			var envelope struct {
				Operation string `json:"operation"`
				Error     struct {
					Code    string `json:"code"`
					Details struct {
						ArchivePath string         `json:"archive_path"`
						Checks      []export.Check `json:"checks"`
					} `json:"details"`
				} `json:"error"`
			}
			if decodeErr := json.Unmarshal(diagnostics.Bytes(), &envelope); decodeErr != nil {
				t.Fatal(decodeErr)
			}
			if cli.ExitCode(err) != 6 || out.Len() != 0 || envelope.Operation != operation || envelope.Error.Code != "archive-invalid" || envelope.Error.Details.ArchivePath != invalid.ArchivePath || !reflect.DeepEqual(envelope.Error.Details.Checks, checks) {
				t.Fatalf("JSON refusal = %v, stdout=%q, stderr=%q", err, out.String(), diagnostics.String())
			}
		})
	}
}
