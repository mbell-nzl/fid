//go:build integration

package integration

import (
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
	"golang.org/x/sys/unix"
)

func TestAcceptedBuildRefusesNestedWorktreeExecutables(t *testing.T) {
	t.Parallel()
	source := acceptanceSources(t)
	revision := p22GitOutput(t, source, "rev-parse", "HEAD")
	first := buildAcceptanceFID(t, source)
	journey := newBackupJourney(t)
	empty, dirtyEmpty := gittest.NewWorkspace(t), gittest.NewWorkspace(t)
	id, err := config.ReadProjectIdentity(journey.workspace)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{empty, dirtyEmpty} {
		if err := config.EnsureProjectIdentity(target, id); err != nil {
			t.Fatal(err)
		}
	}
	installedFID(t, journey.env, journey.workspace, first, "--json", "maintenance", "accept-build",
		"--protect", journey.workspace, "--protect", empty, "--protect", dirtyEmpty).expectExit(t, 0)
	installedFID(t, journey.env, journey.workspace, first, "--json", "backup").expectExit(t, 0)

	// Match the loop's nested worktree layout. Ignore it in the enclosing
	// checkout so Go stamps that checkout as clean even as the worktree changes.
	p22Write(t, source, ".git/info/exclude", "/.claude/worktrees/\n")
	nested := filepath.Join(source, ".claude", "worktrees", "builder")
	p22Git(t, source, "worktree", "add", "--detach", nested)
	if err := gittest.CheckRepository(nested); err != nil {
		t.Fatal(err)
	}
	changeAcceptanceProgram(t, nested, "Accept this installed fid build for protected ledgers and backups", "Nested clean program")
	commitAcceptanceSources(t, nested, "Unmerged change")
	if p22GitOutput(t, nested, "rev-parse", "HEAD") == revision || p22GitOutput(t, nested, "status", "--porcelain") != "" {
		t.Fatal("nested worktree must have a different clean commit")
	}
	committed := buildAcceptanceFID(t, nested)
	changeAcceptanceProgram(t, nested, "Nested clean program", "Nested dirty program")
	if p22GitOutput(t, nested, "status", "--porcelain") == "" {
		t.Fatal("nested worktree must have uncommitted changes")
	}
	dirty := buildAcceptanceFID(t, nested)

	for _, row := range []struct{ name, binary, target string }{{"committed", committed, empty}, {"dirty", dirty, dirtyEmpty}} {
		t.Run(row.name, func(t *testing.T) {
			assertAcceptanceStamp(t, row.binary, revision)
			assertNestedBuildRefusals(t, journey, row.target, row.binary, first, revision)
			assertNestedBuildRefusesBackupFromCopy(t, journey, row.binary, first)
		})
	}
	t.Run("replaced executable", func(t *testing.T) {
		assertAcceptanceDuringReplacement(t, journey, first, committed, 0)
		assertAcceptanceDuringReplacement(t, journey, committed, first, 4)
	})
	t.Run("same stamp installation and rollback", func(t *testing.T) {
		assertSameStampInstallationAndRollback(t, journey, first, committed, dirty, revision)
	})
	t.Run("unreadable executable", func(t *testing.T) {
		assertUnreadableExecutable(t, journey, first)
	})
}

func changeAcceptanceProgram(t *testing.T, root, original, message string) {
	t.Helper()
	const name = "cmd/fid/accept_build.go"
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(data), original, message, 1)
	if updated == string(data) {
		t.Fatal("test did not change the program")
	}
	p22Write(t, root, name, updated)
}

func assertAcceptanceStamp(t *testing.T, binary, revision string) {
	t.Helper()
	info, err := buildinfo.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	stamp := map[string]string{}
	for _, item := range info.Settings {
		stamp[item.Key] = item.Value
	}
	if stamp["vcs.revision"] != revision || stamp["vcs.modified"] != "false" {
		t.Fatalf("binary must carry the accepted clean stamp, got %v", stamp)
	}
}

func assertNestedBuildRefusals(t *testing.T, journey backupJourney, empty, binary, accepted, revision string) {
	t.Helper()
	ledger := config.LedgerDir(journey.workspace)
	ledgerBefore := acceptanceTreeDigest(t, ledger)
	emptyBefore := acceptanceTreeDigest(t, empty)
	tip := p22GitOutput(t, journey.target, "rev-parse", "refs/heads/main")
	acceptedDigest, runningDigest := acceptanceFileDigest(t, accepted), acceptanceFileDigest(t, binary)
	if acceptedDigest == runningDigest {
		t.Fatal("nested build has identical executable bytes")
	}
	for _, row := range []struct {
		name, root string
		args       []string
	}{
		{"read", journey.workspace, []string{"status"}},
		{"write", journey.workspace, []string{"issue", "create", "--kind", "task", "--title", "Must not append", "--actor", "human:mark", "--idempotency-key", t.Name()}},
		{"rebuild", journey.workspace, []string{"rebuild"}},
		{"restore", empty, []string{"restore"}},
		{"backup", journey.workspace, []string{"backup"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			run := installedFID(t, journey.env, row.root, binary, append([]string{"--json"}, row.args...)...)
			message := run.stderr.String()
			if run.exit != 4 || run.stdout.Len() != 0 || !strings.Contains(message, "repository-unavailable") || !strings.Contains(message, "unaccepted-build") ||
				!strings.Contains(message, revision) || !strings.Contains(message, acceptedDigest) || !strings.Contains(message, runningDigest) {
				t.Errorf("expected refusal naming both executable digests, got exit %d, stdout %q, stderr %q", run.exit, run.stdout.String(), message)
			}
			if acceptanceTreeDigest(t, ledger) != ledgerBefore || acceptanceTreeDigest(t, empty) != emptyBefore ||
				p22GitOutput(t, journey.target, "rev-parse", "refs/heads/main") != tip {
				t.Error("command changed the protected ledger, restore target or backup tip")
			}
		})
	}
}

func acceptanceFileDigest(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data))
}

func acceptanceTreeDigest(t *testing.T, root string) string {
	t.Helper()
	hash := sha256.New()
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintln(hash, strings.TrimPrefix(path, root))
		if !entry.IsDir() {
			_, _ = fmt.Fprintln(hash, acceptanceFileDigest(t, path))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

// Pause real fid before discovery returns using a Git shim. Change the
// installed pathname while the running image is still mapped by the kernel.
func assertAcceptanceDuringReplacement(t *testing.T, journey backupJourney, running, replacement string, wantExit int) {
	t.Helper()
	gate := t.TempDir()
	binary, next := filepath.Join(gate, "fid"), filepath.Join(gate, "next")
	for _, pair := range [][2]string{{running, binary}, {replacement, next}} {
		data, err := os.ReadFile(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pair[1], data, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	fifo := filepath.Join(gate, "release")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	release, err := os.OpenFile(fifo, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = release.Close() }()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
if mkdir "$FID_TEST_GATE/entered" 2>/dev/null; then
    exec 3< "$FID_TEST_GATE/release"
    : > "$FID_TEST_GATE/ready"
    IFS= read -r _ <&3 || exit 1
    exec 3<&-
fi
exec "$FID_TEST_REAL_GIT" "$@"
`
	if err := os.WriteFile(filepath.Join(gate, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	run := &backupJourneyRun{command: exec.CommandContext(t.Context(), binary, "--json", "status")}
	run.command.Dir = journey.workspace
	run.command.Env = append(journey.env, "PATH="+gate+":"+os.Getenv("PATH"), "FID_TEST_GATE="+gate, "FID_TEST_REAL_GIT="+realGit)
	run.command.Stdout, run.command.Stderr = &run.stdout, &run.stderr
	if err := run.command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if run.command.ProcessState == nil {
			_ = run.command.Process.Kill()
			_ = run.command.Wait()
		}
	}()
	waitFile(t, filepath.Join(gate, "ready"))
	if err := os.Rename(next, binary); err != nil {
		t.Fatal(err)
	}
	if _, err := release.WriteString("continue\n"); err != nil {
		t.Fatal(err)
	}
	run.wait().expectExit(t, wantExit)
	if wantExit == 4 && (!strings.Contains(run.stderr.String(), "unaccepted-build") ||
		!strings.Contains(run.stderr.String(), acceptanceFileDigest(t, running))) {
		t.Fatalf("refusal did not identify the executing image: %s", run.stderr.String())
	}
}

func assertSameStampInstallationAndRollback(t *testing.T, journey backupJourney, first, second, refused, revision string) {
	t.Helper()
	path := filepath.Join(filepath.Dir(journey.configPath), "accepted-build.json")
	installedFID(t, journey.env, journey.workspace, second, "--json", "maintenance", "accept-build").expectExit(t, 0)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record config.AcceptedBuilds
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if record.Current != revision || record.Previous != revision ||
		record.CurrentDigest != acceptanceFileDigest(t, second) || record.PreviousDigest != acceptanceFileDigest(t, first) {
		t.Fatalf("two different executables with the same stamp must keep distinct identities: %s", data)
	}
	installedFID(t, journey.env, journey.workspace, second, "--json", "maintenance", "accept-build").expectExit(t, 0)
	if after, err := os.ReadFile(path); err != nil || string(after) != string(data) {
		t.Fatalf("re-accepting the exact executable changed the record: %s, %v", after, err)
	}
	installedFID(t, journey.env, journey.workspace, first, "--json", "status").expectExit(t, 0)
	installedFID(t, journey.env, journey.workspace, second, "--json", "status").expectExit(t, 0)
	expectBuildRefusal(t, installedFID(t, journey.env, journey.workspace, refused, "--json", "status"),
		acceptanceFileDigest(t, second), acceptanceFileDigest(t, refused))
}

func assertUnreadableExecutable(t *testing.T, journey backupJourney, binary string) {
	t.Helper()
	empty := journey.environment(t.TempDir())
	installedFID(t, empty, journey.workspace, binary, "--json", "maintenance", "accept-build").expectExit(t, 0)
	if err := os.Chmod(binary, 0o111); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(binary, 0o700); err != nil {
			t.Error(err)
		}
	})
	if _, err := os.ReadFile(binary); !errors.Is(err, os.ErrPermission) {
		if err == nil {
			t.Skip("runner can read executable with no read permissions")
		}
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(journey.configPath), "accepted-build.json")
	acceptanceBefore := acceptanceFileDigest(t, path)
	denied := installedFID(t, journey.env, journey.workspace, binary, "--json", "maintenance", "accept-build")
	denied.expectExit(t, 4)
	if !strings.Contains(denied.stderr.String(), "accepted-build-unavailable") || acceptanceFileDigest(t, path) != acceptanceBefore {
		t.Fatalf("unreadable executable replaced acceptance or did not refuse: %s", denied.stderr.String())
	}
	before := acceptanceTreeDigest(t, config.LedgerDir(journey.workspace))
	run := installedFID(t, journey.env, journey.workspace, binary, "--json", "status")
	run.expectExit(t, 4)
	if run.stdout.Len() != 0 || !strings.Contains(run.stderr.String(), "accepted-build-unavailable") {
		t.Fatalf("unreadable running executable did not refuse access: %s", run.stderr.String())
	}
	if acceptanceTreeDigest(t, config.LedgerDir(journey.workspace)) != before {
		t.Fatal("unreadable executable changed the protected ledger")
	}
	installedFID(t, empty, journey.workspace, binary, "--json", "status").expectExit(t, 0)
	installedFID(t, journey.environment(t.TempDir()), journey.workspace, binary, "--json", "status").expectExit(t, 0)
}

func assertNestedBuildRefusesBackupFromCopy(t *testing.T, journey backupJourney, binary, accepted string) {
	t.Helper()
	t.Run("copy backup", func(t *testing.T) {
		copied := t.TempDir()
		if err := os.CopyFS(copied, os.DirFS(journey.workspace)); err != nil {
			t.Fatal(err)
		}
		if err := gittest.CheckRepository(copied); err != nil {
			t.Fatal(err)
		}
		installedFID(t, journey.env, copied, binary, "--json", "rebuild").expectExit(t, 0)
		installedFID(t, journey.env, copied, binary, "--json", "issue", "create", "--kind", "task",
			"--title", "Copy only", "--actor", "human:mark", "--idempotency-key", "copy-only").expectExit(t, 0)
		ledgerBefore := acceptanceTreeDigest(t, config.LedgerDir(journey.workspace))
		copyBefore := acceptanceTreeDigest(t, config.LedgerDir(copied))
		tip := p22GitOutput(t, journey.target, "rev-parse", "refs/heads/main")
		run := installedFID(t, journey.env, copied, binary, "--json", "backup")
		expectBuildRefusal(t, run, acceptanceFileDigest(t, accepted), acceptanceFileDigest(t, binary))
		if !strings.Contains(run.stderr.String(), "protected backup folder") {
			t.Fatalf("copy backup refusal: %s", run.stderr.String())
		}
		if acceptanceTreeDigest(t, config.LedgerDir(journey.workspace)) != ledgerBefore ||
			acceptanceTreeDigest(t, config.LedgerDir(copied)) != copyBefore ||
			p22GitOutput(t, journey.target, "rev-parse", "refs/heads/main") != tip {
			t.Fatal("refused copy backup changed a ledger or the backup tip")
		}
	})
}
