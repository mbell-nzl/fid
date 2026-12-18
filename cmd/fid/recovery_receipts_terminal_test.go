//go:build linux

package main

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/artifactverify"
	"github.com/mbell-nzl/fid/internal/backup"
	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/export"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/spf13/cobra"
)

func runRecoveryHuman(t *testing.T, workspace string, outScreen, errScreen *display.Screen, noColor string, action func(*cobra.Command) error) commandExecutionResult {
	t.Helper()
	out, readOut := humanTestDestination(t, outScreen)
	diagnostics, readErr := humanTestDestination(t, errScreen)
	cmd := newRootCommandAt(workspace)
	cmd.SetOut(out)
	cmd.SetErr(diagnostics)
	cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
		environ: []string{"PAGER=exit 99", "XDG_CONFIG_HOME=" + t.TempDir(), noColor}, screen: display.TerminalScreen,
	}))
	err := action(cmd)
	return commandExecutionResult{stdout: readOut(), stderr: readErr(), err: err}
}

func TestRecoveryReceiptTerminal(t *testing.T) {
	t.Parallel()
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, transport := range []struct {
		name    string
		screen  *display.Screen
		noColor string
		color   bool
	}{
		{"pipe", nil, "", false},
		{"narrow terminal", &display.Screen{Width: 53, Height: 1}, "", true},
		{"wide terminal", &display.Screen{Width: 160, Height: 1}, "", true},
		{"NO_COLOR", &display.Screen{Width: 53, Height: 1}, "NO_COLOR=1", false},
		{"empty NO_COLOR", &display.Screen{Width: 53, Height: 1}, "NO_COLOR=", true},
	} {
		t.Run(transport.name, func(t *testing.T) {
			t.Parallel()
			projectID, commit := "project-"+strings.Repeat("a", 32), strings.Repeat("b", 40)
			ledger := "/long ledger path with spaces/" + strings.Repeat("segment/", 12)
			artifactID := "ART-" + strings.Repeat("c", 100)
			workspace := clonePristineWorkspace(t)
			archive := filepath.Join(t.TempDir(), "archive with spaces.zip")
			created := executeCommandForTest(workspace, "export", "create", archive, "--json")
			if created.err != nil {
				t.Fatalf("create fixture: %#v", created)
			}
			digest := decodeCanonicalResult(t, created.stdout)["export"].(map[string]any)["archive_digest"].(string)
			identity, err := config.ReadProjectIdentity(workspace)
			if err != nil {
				t.Fatal(err)
			}
			target := gittest.NewWorkspace(t)
			for _, test := range []struct {
				name              string
				action            func(*cobra.Command) error
				want, id, extraID string
				warning           bool
			}{
				{"backup", func(cmd *cobra.Command) error {
					return renderBackupSuccess(cmd, backup.Record{ProjectID: &projectID, Commit: &commit, Outcome: backup.OutcomePushed}, "/record")
				}, "✓ Pushed backup " + projectID + "/ · commit " + commit, projectID + "/", commit, false},
				{"unchanged backup", func(cmd *cobra.Command) error {
					return renderBackupSuccess(cmd, backup.Record{ProjectID: &projectID, Commit: &commit, Outcome: backup.OutcomeUnchanged}, "/record")
				}, "✓ Kept backup " + projectID + "/ · unchanged at commit " + commit, projectID + "/", commit, false},
				{"restore", func(cmd *cobra.Command) error {
					return renderRestoreSuccess(cmd, backup.Restored{ProjectID: projectID, Commit: commit}, ledger)
				}, "✓ Restored " + projectID + "/ · commit " + commit + " · ledger " + ledger + "/", projectID + "/", commit, false},
				{"artifact available", func(cmd *cobra.Command) error {
					return renderArtifactSuccess(cmd, artifactverify.Artifact{ID: artifactID, Availability: "available"})
				}, "✓ Verified " + artifactID + " · availability: available", artifactID, "", false},
				{"artifact missing", func(cmd *cobra.Command) error {
					return renderArtifactSuccess(cmd, artifactverify.Artifact{ID: artifactID, Availability: "missing"})
				}, "⚠ Verified " + artifactID + " · availability: missing", artifactID, "", true},
				{"export create", func(cmd *cobra.Command) error {
					cmd.SetArgs([]string{"export", "create", archive})
					return cmd.Execute()
				}, "✓ Created export " + archive + " · digest " + digest, archive, digest, false},
				{"export validate", func(cmd *cobra.Command) error {
					cmd.SetArgs([]string{"export", "validate", archive})
					return cmd.Execute()
				}, "✓ Validated export " + archive + " · status valid", archive, "", false},
				{"export import", func(cmd *cobra.Command) error {
					cmd.SetArgs([]string{"export", "import", archive, "--repository", target, "--idempotency-key", "terminal-import"})
					return cmd.Execute()
				}, "✓ Imported " + identity + " · repository " + gittest.ResolvedPath(t, target), identity, "", false},
			} {
				got := runRecoveryHuman(t, workspace, transport.screen, &display.Screen{Width: 160, Height: 1}, transport.noColor, test.action)
				plain := ansi.ReplaceAllString(got.stdout, "")
				assertRecoveryReceipt(t, commandExecutionResult{stdout: plain, stderr: got.stderr, err: got.err}, test.want, test.id, test.extraID)
				if strings.ContainsRune(got.stdout, '\x1b') != transport.color {
					t.Fatalf("%s colour mismatch: %q", test.name, got.stdout)
				}
				if transport.color {
					prefix := "\033[32m✓ "
					if test.warning {
						prefix = "\033[33m⚠ "
					}
					if !strings.HasPrefix(got.stdout, prefix) || !strings.Contains(got.stdout, "\033[36m"+test.id+"\033[0m") {
						t.Fatalf("%s missing semantic roles: %q", test.name, got.stdout)
					}
					if test.extraID != "" && !strings.Contains(got.stdout, "\033[36m"+test.extraID+"\033[0m") {
						t.Fatalf("%s lost full reference role: %q", test.name, got.stdout)
					}
				}
				if test.name == "backup" && transport.screen != nil {
					wantLines := 1
					if transport.screen.Width == 53 {
						wantLines = 3
					}
					if strings.Count(plain, "\n") != wantLines {
						t.Fatalf("destination width not used: %q", plain)
					}
				}
			}
		})
	}
}

func TestRecoveryRefusalTerminal(t *testing.T) {
	t.Parallel()
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	entry := "journal/entry with spaces.jsonl"
	invalid := &export.InvalidArchiveError{ArchivePath: "/archive.zip", Checks: []export.Check{{Code: "entry-missing", Entry: &entry, Detail: "declared entry is absent"}}}
	for _, test := range []struct {
		name   string
		render func(*cobra.Command) error
		code   string
		exit   int
	}{
		{"backup", func(cmd *cobra.Command) error {
			return renderBackupFailure(cmd, &backup.Error{Kind: backup.KindNoTarget, Path: "/config with spaces/config.toml", Message: "no backup target set"})
		}, "invalid-argument", 2},
		{"restore", func(cmd *cobra.Command) error {
			return renderRestoreFailure(cmd, "/repository", &backup.Error{Kind: backup.KindLedgerExists, Message: "a ledger already exists"})
		}, "project-already-initialized", 4},
		{"export validate", func(cmd *cobra.Command) error {
			return renderExportError(cmd, "export.validate", invalid.ArchivePath, invalid)
		}, "archive-invalid", 6},
		{"export import", func(cmd *cobra.Command) error {
			return renderExportError(cmd, "export.import", invalid.ArchivePath, &export.ImportTargetConflictError{TargetRoot: "/target", Reason: "different-import"})
		}, "import-target-conflict", 4},
		{"artifact verify", func(cmd *cobra.Command) error {
			return renderArtifactError(cmd, "artifact.verify", errors.New("Artifact ART-missing not found"))
		}, "invalid-argument", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			for _, transport := range []struct {
				screen  *display.Screen
				noColor string
				color   bool
			}{
				{nil, "", false},
				{&display.Screen{Width: 53, Height: 1}, "", true},
				{&display.Screen{Width: 53, Height: 1}, "NO_COLOR=1", false},
			} {
				got := runRecoveryHuman(t, t.TempDir(), &display.Screen{Width: 160, Height: 1}, transport.screen, transport.noColor, test.render)
				plain := ansi.ReplaceAllString(got.stderr, "")
				if cli.ExitCode(got.err) != test.exit || got.stdout != "" || !strings.HasPrefix(plain, "✗ error: ") || !strings.Contains(plain, "reason: "+test.code) || strings.ContainsRune(got.stderr, '\x1b') != transport.color {
					t.Fatalf("refusal = %#v", got)
				}
				if test.name == "export validate" && (!strings.Contains(plain, entry) || !strings.Contains(plain, "check: entry-missing;")) {
					t.Fatalf("refusal omitted archive check: %q", got.stderr)
				}
				if transport.color && !strings.HasPrefix(got.stderr, "\033[31m✗ error: ") {
					t.Fatalf("refusal missing error role: %q", got.stderr)
				}
			}
		})
	}
}
