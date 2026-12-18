//go:build linux

package main

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/bootstrap"
	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/maintenance"
	"github.com/spf13/cobra"
)

func runSetupProjectionHuman(t *testing.T, outScreen, errScreen *display.Screen, noColor string, action func(*cobra.Command) error) commandExecutionResult {
	t.Helper()
	out, readOut := humanTestDestination(t, outScreen)
	diagnostics, readErr := humanTestDestination(t, errScreen)
	cmd := newRootCommandAt(t.TempDir())
	cmd.SetOut(out)
	cmd.SetErr(diagnostics)
	cmd.SetContext(context.WithValue(context.Background(), displayEnvironmentKey{}, displayEnvironment{
		environ: []string{"PAGER=exit 99", noColor}, screen: display.TerminalScreen,
	}))
	err := action(cmd)
	return commandExecutionResult{stdout: readOut(), stderr: readErr(), err: err}
}

func TestSetupProjectionTerminal(t *testing.T) {
	t.Parallel()
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	root := "/long repository with spaces/" + strings.Repeat("segment/", 12) + "tab\there"
	id := "project-" + strings.Repeat("a", 32)
	entity := "/long journal path with spaces/" + strings.Repeat("segment/", 12) + "events.jsonl:7"
	message := strings.Repeat("Keep every word of this finding ", 7) + "controls\n\r\t\x1b"
	warning := maintenance.Finding{Check: "journal", EntityID: entity, Message: message}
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
			for _, test := range []struct {
				name, prefix, evidence string
				action                 func(*cobra.Command) error
				stderr                 bool
				exit                   int
				role                   string
			}{
				{"init", "✓ Initialized " + id, cli.EscapeControlText(filepath.Join(root, config.ProjectIdentityFileName)), func(cmd *cobra.Command) error {
					return renderInitSuccess(cmd, root, bootstrap.InitResult{ProjectID: id})
				}, false, 0, "32"},
				{"rebuild upgrades", "✓ Rebuilt ", "upgraded 2 events", func(cmd *cobra.Command) error {
					return renderRebuildSuccess(cmd, root, journal.ReplayStats{EventsReplayed: 3, FilesReplayed: 2, UpgradedEvents: 2}, false, time.Second)
				}, false, 0, "32"},
				{"maintenance pass", "✓ Checked maintenance · pass", "pass", func(cmd *cobra.Command) error {
					return renderMaintenanceSuccess(cmd, maintenanceCheckResult{Status: "pass"})
				}, false, 0, "32"},
				{"maintenance warning", "⚠ Maintenance check: warn", cli.EscapeControlText(entity) + ": " + cli.EscapeControlText(message), func(cmd *cobra.Command) error {
					return renderMaintenanceSuccess(cmd, maintenanceCheckResult{Status: "warn", Warnings: []maintenance.Finding{warning}})
				}, false, 0, "33"},
				{"maintenance failure", "✗ error: maintenance check found integrity divergence", cli.EscapeControlText(entity) + ": " + cli.EscapeControlText(message), func(cmd *cobra.Command) error {
					return renderMaintenanceDivergence(cmd, maintenanceCheckResult{Status: "fail", Errors: []maintenance.Finding{warning}, Warnings: []maintenance.Finding{warning}})
				}, true, 6, "31"},
				{"vacuum", "✗ error: maintenance vacuum is unavailable;", "compacting the projection is not implemented", renderMaintenanceVacuumUnavailable, true, 5, "31"},
				{"init refusal", "✗ error: project is already initialized", "reason: project-already-initialized;", func(cmd *cobra.Command) error {
					return renderInitFailure(cmd, root, &bootstrap.AlreadyInitializedError{Path: config.LedgerDir(root)})
				}, true, 4, "31"},
				{"backup setup failure", "✗ error: ledger initialized, but backup target setup failed:", "failed to save backup target", func(cmd *cobra.Command) error {
					return renderInitBackupFailure(cmd, errors.New("failed to save backup target"))
				}, true, 7, "31"},
				{"rebuild refusal", "✗ error: projection rebuild failed", "reason: internal-error", func(cmd *cobra.Command) error {
					return renderRebuildOperationError(cmd, false, errors.New("fixture failure"))
				}, true, 7, "31"},
			} {
				// Give the unused destination a different width and colour state.
				outScreen, errScreen := transport.screen, &display.Screen{Width: 80, Height: 1}
				if test.stderr {
					outScreen, errScreen = &display.Screen{Width: 80, Height: 1}, transport.screen
				}
				got := runSetupProjectionHuman(t, outScreen, errScreen, transport.noColor, test.action)
				text, unused := got.stdout, got.stderr
				if test.stderr {
					text, unused = got.stderr, got.stdout
				}
				plain := ansi.ReplaceAllString(text, "")
				flat := strings.Join(strings.Fields(plain), " ")
				exit := 0
				if got.err != nil {
					exit = cli.ExitCode(got.err)
				}
				if exit != test.exit || unused != "" || !strings.HasPrefix(flat, test.prefix) || !strings.Contains(flat, strings.Join(strings.Fields(test.evidence), " ")) {
					t.Fatalf("%s result = %#v, want prefix %q and evidence %q", test.name, got, test.prefix, test.evidence)
				}
				if strings.ContainsRune(text, '\x1b') != transport.color || strings.ContainsAny(plain, "\t\r\x1b") {
					t.Fatalf("%s colour/controls = %q", test.name, text)
				}
				if transport.color && !strings.HasPrefix(text, "\033["+test.role+"m") {
					t.Fatalf("%s missing semantic role: %q", test.name, text)
				}
				if test.name == "init" || test.name == "rebuild upgrades" {
					ledger := cli.EscapeControlText(filepath.ToSlash(config.LedgerDir(root)))
					if !strings.Contains(plain, ledger) || strings.Contains(plain, "…") {
						t.Fatalf("%s cut or broke the structured ledger path: %q", test.name, plain)
					}
				}
				if test.name == "init" && !strings.Contains(plain, test.evidence) {
					t.Fatalf("init cut or broke the identity path %q: %q", test.evidence, plain)
				}
				if test.name == "maintenance warning" || test.name == "maintenance failure" {
					assertSetupFindingWidth(t, plain, entity, transport.screen)
				}
			}
		})
	}
}

func assertSetupFindingWidth(t *testing.T, plain, entity string, screen *display.Screen) {
	t.Helper()
	width := 72
	if screen != nil {
		width = screen.Width
	}
	for _, line := range strings.Split(strings.TrimSuffix(plain, "\n"), "\n") {
		if !strings.Contains(line, entity) && display.VisibleWidth(line) > width {
			t.Fatalf("line exceeds destination width %d: %q", width, line)
		}
	}
	if screen == nil || screen.Width == 53 {
		if !strings.Contains(plain, "\n  Keep every word") && !strings.Contains(plain, "\n         Keep every word") {
			t.Fatalf("long finding did not wrap: %q", plain)
		}
	}
}

func TestInitBackupPromptHumanOutput(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{"\n", "", "../backups with spaces.git\n"} {
		t.Run(answer, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "long config directory with spaces", "config.toml")
			got := runSetupProjectionHuman(t, &display.Screen{Width: 53, Height: 1}, nil, "", func(cmd *cobra.Command) error {
				cmd.SetIn(strings.NewReader(answer))
				return promptInitBackupTarget(cmd, path)
			})
			if got.err != nil || got.stderr != "" || !strings.HasPrefix(got.stdout, "\033[35mBackup repository") {
				t.Fatalf("backup prompt = %#v", got)
			}
			if answer != "" && answer != "\n" {
				if !strings.Contains(got.stdout, "\033[32m✓ Saved backup target\033[0m\033[32m · config "+path+"\033[0m\n") {
					t.Fatalf("backup save receipt = %q", got.stdout)
				}
			} else if strings.Contains(got.stdout, "✓") {
				t.Fatalf("skipped setup reported a save: %q", got.stdout)
			}
		})
	}
}
