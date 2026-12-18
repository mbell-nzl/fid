package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/mbell-nzl/fid/internal/backup"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
)

const terminalOddText = "odd\x1b[2J\n\t\u202e\U000e0001"
const terminalEscapedText = `odd\u001b[2J\n\t\u202e\U000e0001`

func assertTerminalLiteral(t *testing.T, output, path string) {
	t.Helper()
	want := strings.ReplaceAll(path, terminalOddText, terminalEscapedText)
	if !strings.Contains(output, want) {
		t.Errorf("output = %q, want escaped literal %q", output, want)
	}
	for _, r := range output {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			t.Errorf("output contains raw %U: %q", r, output)
			break
		}
	}
}

func TestHumanPathOutputEscapesControlsAndFormats(t *testing.T) {
	t.Parallel()
	workspace := gittest.NewNamedWorkspace(t, terminalOddText)
	root := gittest.ResolvedPath(t, workspace)
	t.Run("init", func(t *testing.T) {
		stdout, _ := runFIDCommand(t, workspace, "init", "--prefix", "FID")
		assertTerminalLiteral(t, stdout, config.LedgerDir(root))
		assertTerminalLiteral(t, stdout, filepath.Join(root, config.ProjectIdentityFileName))
	})
	archive := filepath.Join(t.TempDir(), terminalOddText+".zip")
	stdout, _ := runFIDCommand(t, workspace, "--json", "export", "create", archive)
	var exported struct {
		Result struct {
			Export struct {
				ArchivePath string `json:"archive_path"`
			} `json:"export"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &exported); err != nil || exported.Result.Export.ArchivePath != archive {
		t.Fatalf("export JSON changed the path: %q, %v", stdout, err)
	}
	target := gittest.NewNamedWorkspace(t, terminalOddText)
	for _, test := range []struct {
		name, path string
		args       []string
	}{
		{"rebuild", filepath.Join(config.LedgerDir(root), config.DatabaseFileName), []string{"rebuild"}},
		{"export create", archive, []string{"export", "create", archive}},
		{"export validate", archive, []string{"export", "validate", archive}},
		{"export import", gittest.ResolvedPath(t, target), []string{"export", "import", archive, "--repository", target, "--idempotency-key", "odd-path"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			stdout, _ := runFIDCommand(t, workspace, test.args...)
			assertTerminalLiteral(t, stdout, test.path)
		})
	}
	t.Run("journal diagnostic", func(t *testing.T) {
		_, stderr, _ := runFIDCommandExpectError(t, workspace, "journal", "inspect", "missing")
		assertTerminalLiteral(t, stderr, filepath.Join(config.LedgerDir(root), config.JournalDirName))
	})
	t.Run("restore success", func(t *testing.T) {
		cmd := newRootCommandAt(workspace)
		var output bytes.Buffer
		cmd.SetOut(&output)
		if err := renderRestoreSuccess(cmd, backup.Restored{ProjectID: "project-test", Commit: strings.Repeat("a", 40)}, config.LedgerDir(root)); err != nil {
			t.Fatal(err)
		}
		assertTerminalLiteral(t, output.String(), config.LedgerDir(root))
	})
	t.Run("backup target prompt", func(t *testing.T) {
		cmd := newRootCommandAt(workspace)
		var output bytes.Buffer
		cmd.SetOut(&output)
		cmd.SetIn(strings.NewReader("/tmp/unused-backup-target\n"))
		path := filepath.Join(t.TempDir(), terminalOddText, "config.toml")
		if err := promptInitBackupTarget(cmd, path); err != nil {
			t.Fatal(err)
		}
		assertTerminalLiteral(t, output.String(), path)
	})
}

func TestHumanTitlesEscapeFormatCharactersAndJSONPreservesThem(t *testing.T) {
	t.Parallel()
	workspace := gittest.NewWorkspace(t)
	runInitCommand(t, workspace, "init", "--prefix", "FID", "--json")
	title := "title\u202eend"
	stdout, _ := runFIDCommand(t, workspace, "--json", "issue", "create", "--kind", "task", "--title", title, "--actor", "human:test", "--idempotency-key", "format-title")
	var created struct {
		Result struct {
			Issue struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"issue"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &created); err != nil || created.Result.Issue.Title != title || created.Result.Issue.ID == "" {
		t.Fatalf("create JSON = %q, %v", stdout, err)
	}
	for _, args := range [][]string{{"status"}, {"show", created.Result.Issue.ID}, {"issue", "get", created.Result.Issue.ID}, {"issue", "list"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			stdout, _ := runFIDCommand(t, workspace, args...)
			if strings.Contains(stdout, title) || !strings.Contains(stdout, `title\u202eend`) {
				t.Fatalf("human title = %q; want escaped format character", stdout)
			}
		})
	}
}

func TestHumanDiagnosticPathsEscapeControlsAndFormats(t *testing.T) {
	t.Parallel()
	path := "/tmp/" + terminalOddText + "/journal.jsonl"
	for _, test := range []struct {
		name string
		err  error
	}{
		{"corrupt journal", &journal.CorruptJournalError{File: path, Line: 1, Err: fmt.Errorf("read %s", path)}},
		{"prior conflict", &journal.PreconditionConflictError{File: path, Line: 1}},
		{"read failure", fmt.Errorf("read %s: unavailable", path)},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			cmd := newRootCommandAt(t.TempDir())
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			if err := renderDiagnosticError(cmd, test.err); err != nil {
				t.Fatal(err)
			}
			if stdout.Len() != 0 {
				t.Fatalf("diagnostic wrote to stdout: %q", stdout.String())
			}
			assertTerminalLiteral(t, stderr.String(), path)
		})
	}
}

func TestStatusFormatCharactersInPaths(t *testing.T) {
	t.Parallel()
	fixture := newStatusFixture(t, 2*time.Hour)
	fixture.configHome = filepath.Join(t.TempDir(), terminalOddText)
	path := filepath.Join(fixture.configHome, "fid", "config.toml")
	text := fixture.run("status")
	if text.err != nil {
		t.Fatal(text.err)
	}
	assertTerminalLiteral(t, text.stdout, path)
	result := fixture.run("--json", "status")
	if result.err != nil {
		t.Fatal(result.err)
	}
	if got := statusBackupJSON(t, result.stdout)["user_config_path"]; got != path {
		t.Fatalf("JSON path = %q, want %q", got, path)
	}
}
