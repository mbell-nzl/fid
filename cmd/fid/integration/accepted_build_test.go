//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

// Build in a private Git repository so the clean and dirty VCS stamps are
// genuine even when the checkout running this test has uncommitted changes.
func acceptanceSources(t *testing.T) string {
	t.Helper()
	root := gittest.NewWorkspace(t)
	source := integrationRepositoryRoot()
	for _, name := range []string{"cmd", "internal", "migrations"} {
		if err := os.CopyFS(filepath.Join(root, name), os.DirFS(filepath.Join(source, name))); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join(source, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p22Write(t, root, "stamp.txt", "first build\n")
	p22Git(t, root, "add", "-f", "stamp.txt")
	commitAcceptanceSources(t, root, "First build")
	return root
}

func commitAcceptanceSources(t *testing.T, root, message string) {
	t.Helper()
	p22Git(t, root, "add", "-A")
	p22Git(t, root, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false",
		"-c", "core.hooksPath=/dev/null", "commit", "-qm", message)
}

func buildAcceptanceFID(t *testing.T, root string) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "fid")
	// Keep the real VCS stamp while allowing temporary source copies to
	// share compiled packages in Go's build cache.
	command := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-buildvcs=true", "-o", binary, "./cmd/fid")
	command.Dir = root
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build stamped fid: %v\n%s", err, output)
	}
	return binary
}

func installedFID(t *testing.T, env []string, root, binary string, args ...string) *backupJourneyRun {
	t.Helper()
	run := &backupJourneyRun{command: exec.CommandContext(t.Context(), binary, args...)}
	run.command.Dir, run.command.Env = root, env
	run.command.Stdout, run.command.Stderr = &run.stdout, &run.stderr
	if err := run.command.Start(); err != nil {
		t.Fatal(err)
	}
	return run.wait()
}

func expectBuildRefusal(t *testing.T, run *backupJourneyRun, current, running string) {
	t.Helper()
	run.expectExit(t, 4)
	if run.stdout.Len() != 0 || !strings.Contains(run.stderr.String(), current) ||
		!strings.Contains(run.stderr.String(), running) || !strings.Contains(run.stderr.String(), "unaccepted-build") {
		t.Fatalf("refusal does not name both builds: %s", run.stderr.String())
	}
}

func TestAcceptedBuildInstallationAndRollback(t *testing.T) {
	t.Parallel()
	source := acceptanceSources(t)
	firstRevision := p22GitOutput(t, source, "rev-parse", "HEAD")
	first := buildAcceptanceFID(t, source)
	journey := newBackupJourney(t)
	workspace, env := journey.workspace, journey.env
	another := gittest.NewNamedWorkspace(t, "kauri")
	installedFID(t, env, another, first, "--json", "init").expectExit(t, 0)
	id, err := config.ReadProjectIdentity(workspace)
	if err != nil {
		t.Fatal(err)
	}
	empty := gittest.NewWorkspace(t)
	if err := config.EnsureProjectIdentity(empty, id); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	installedFID(t, env, outside, first, "--json", "maintenance", "accept-build", "--protect", another).expectExit(t, 0)
	assertStaleWorktreeRegistrationRefused(t, journey, first, outside, id)
	installedFID(t, env, outside, first, "--json", "maintenance", "accept-build",
		"--protect", workspace, "--protect", another, "--protect", empty).expectExit(t, 0)
	recordPath := filepath.Join(filepath.Dir(journey.configPath), "accepted-build.json")
	before, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	installedFID(t, env, workspace, first, "--json", "status").expectExit(t, 0)
	installedFID(t, env, workspace, first, "--json", "backup").expectExit(t, 0)

	// A build of the accepted commit with a dirty tree must still refuse.
	p22Write(t, source, "stamp.txt", "new build\n")
	dirty := buildAcceptanceFID(t, source)
	expectBuildRefusal(t, installedFID(t, env, workspace, dirty, "--json", "status"), firstRevision, "(modified)")
	denied := installedFID(t, env, outside, dirty, "--json", "maintenance", "accept-build")
	denied.expectExit(t, 4)
	if !strings.Contains(denied.stderr.String(), "(modified)") {
		t.Fatalf("dirty installation refusal: %s", denied.stderr.String())
	}
	if after, err := os.ReadFile(recordPath); err != nil || string(after) != string(before) {
		t.Fatalf("dirty installation changed acceptance: %q, %v", after, err)
	}

	commitAcceptanceSources(t, source, "Second build")
	secondRevision := p22GitOutput(t, source, "rev-parse", "HEAD")
	second := buildAcceptanceFID(t, source)
	expectBuildRefusal(t, installedFID(t, env, workspace, second, "--json", "status"), firstRevision, secondRevision)
	expectBuildRefusal(t, installedFID(t, env, another, second, "--json", "rebuild"), firstRevision, secondRevision)
	expectBuildRefusal(t, installedFID(t, env, empty, second, "--json", "restore"), firstRevision, secondRevision)
	installedFID(t, env, empty, first, "--json", "restore").expectExit(t, 0)

	// Keep Go's toolchain caches in the suite environment but point it at
	// this installation's isolated config. Disable telemetry there as well.
	goEnv := append(os.Environ(), "XDG_CONFIG_HOME="+filepath.Dir(filepath.Dir(journey.configPath)))
	installedFID(t, goEnv, source, "go", "telemetry", "off").expectExit(t, 0)
	run := installedFID(t, goEnv, source, "go", "run", "-trimpath", "./cmd/fid", "--json", "--project", workspace, "status")
	run.expectExit(t, 1) // go run reports the program's nonzero exit as its own exit 1.
	message := run.stderr.String()
	if run.stdout.Len() != 0 || !strings.Contains(message, firstRevision) ||
		(!strings.Contains(message, "unstamped") && !strings.Contains(message, secondRevision)) ||
		!strings.Contains(message, "unaccepted-build") || !strings.Contains(message, "exit status 4") {
		t.Fatalf("go run did not refuse the protected ledger: %s", message)
	}

	// A full copy of the ledger is safe to replay using the unaccepted
	// build. The same project ID must still protect the remote folder.
	copied := t.TempDir()
	if err := os.CopyFS(copied, os.DirFS(workspace)); err != nil {
		t.Fatal(err)
	}
	if err := gittest.CheckRepository(copied); err != nil {
		t.Fatal(err)
	}
	installedFID(t, env, copied, second, "--json", "rebuild").expectExit(t, 0)
	expectBuildRefusal(t, installedFID(t, env, copied, second, "--json", "backup"), firstRevision, secondRevision)

	// A different project's folder in the same target remains available.
	// Reading the protected folder to restore into an unlisted repository
	// is also safe, because it cannot update the remote backup.
	unlisted := gittest.NewNamedWorkspace(t, "unlisted")
	installedFID(t, env, unlisted, second, "--json", "init").expectExit(t, 0)
	installedFID(t, env, unlisted, second, "--json", "backup").expectExit(t, 0)
	restoredCopy := gittest.NewWorkspace(t)
	if err := config.EnsureProjectIdentity(restoredCopy, id); err != nil {
		t.Fatal(err)
	}
	installedFID(t, env, restoredCopy, second, "--json", "restore").expectExit(t, 0)

	// Installation retains the exact registered projects. The formerly
	// accepted executable works immediately if the new one must be rolled back.
	installedFID(t, env, outside, second, "--json", "maintenance", "accept-build").expectExit(t, 0)
	installedFID(t, env, outside, second, "--json", "maintenance", "accept-build").expectExit(t, 0)
	after, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	var accepted config.AcceptedBuilds
	if err := json.Unmarshal(after, &accepted); err != nil || accepted.Current != secondRevision ||
		accepted.Previous != firstRevision || accepted.CurrentDigest != acceptanceFileDigest(t, second) ||
		accepted.PreviousDigest != acceptanceFileDigest(t, first) || len(accepted.Ledgers) != 3 || len(accepted.BackupFolders) != 2 {
		t.Fatalf("installation record = %s, %v", after, err)
	}
	installedFID(t, env, another, second, "--json", "status").expectExit(t, 0)
	installedFID(t, env, workspace, first, "--json", "issue", "create", "--kind", "task", "--title", "Rolled back",
		"--actor", "human:mark", "--idempotency-key", "rollback").expectExit(t, 0)
	installedFID(t, env, workspace, first, "--json", "backup").expectExit(t, 0)
}

func TestAcceptedBuildProtectResolvesRepositoryAliases(t *testing.T) {
	t.Parallel()
	source := acceptanceSources(t)
	revision := p22GitOutput(t, source, "rev-parse", "HEAD")
	installed := buildAcceptanceFID(t, source)
	p22Write(t, source, "stamp.txt", "dirty build\n")
	dirty := buildAcceptanceFID(t, source)
	journey := newBackupJourney(t)
	intended := gittest.NewNamedWorkspace(t, "intended")
	installedFID(t, journey.env, intended, installed, "--json", "init", "--prefix", "INT").expectExit(t, 0)
	id, err := config.ReadProjectIdentity(intended)
	if err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(intended, "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(journey.workspace, "recent")
	if err := os.Symlink(child, alias); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		name, path string
		gitEnv     []string
	}{
		{name: "relative", path: "recent/.."},
		{name: "absolute", path: alias + "/.."},
		{name: "relative git dir", path: intended, gitEnv: []string{"GIT_DIR=.git"}},
		{name: "absolute git dir and worktree", path: intended, gitEnv: []string{
			"GIT_DIR=" + filepath.Join(journey.workspace, ".git"), "GIT_WORK_TREE=" + journey.workspace,
		}},
		{name: "common dir", path: intended, gitEnv: []string{"GIT_COMMON_DIR=" + filepath.Join(journey.workspace, ".git")}},
		{name: "inherited worktree config", path: intended, gitEnv: []string{
			"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.worktree", "GIT_CONFIG_VALUE_0=" + journey.workspace,
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			configHome := t.TempDir()
			env := journey.environment(configHome)
			installEnv := append(slices.Clone(env), row.gitEnv...)
			installedFID(t, installEnv, journey.workspace, installed, "--json", "maintenance", "accept-build", "--protect", row.path).expectExit(t, 0)
			data, err := os.ReadFile(filepath.Join(configHome, "fid", "accepted-build.json"))
			if err != nil {
				t.Fatal(err)
			}
			var record config.AcceptedBuilds
			if err := json.Unmarshal(data, &record); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(record.Ledgers, []string{config.LedgerDir(intended)}) || !slices.Equal(record.BackupFolders, []string{id}) {
				t.Errorf("alias registered the wrong ledger or backup folder: %s", data)
			}
			expectBuildRefusal(t, installedFID(t, env, intended, dirty, "--json", "status"), revision, "(modified)")
			installedFID(t, env, journey.workspace, dirty, "--json", "status").expectExit(t, 0)
		})
	}
}

func TestAcceptedBuildIndependentProjectWhenProtectedLedgerUnreadable(t *testing.T) {
	t.Parallel()
	journey := newBackupJourney(t)
	ledger := config.LedgerDir(journey.workspace)
	// The installed build needs access during registration. Later the
	// registered directory may be unavailable, even though a linked
	// external journal and an ordinary protected file are still reachable.
	sharedJournal := filepath.Join(t.TempDir(), "journal")
	if err := os.Rename(filepath.Join(ledger, config.JournalDirName), sharedJournal); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sharedJournal, filepath.Join(ledger, config.JournalDirName)); err != nil {
		t.Fatal(err)
	}
	source := acceptanceSources(t)
	revision := p22GitOutput(t, source, "rev-parse", "HEAD")
	installed := buildAcceptanceFID(t, source)
	env := journey.env
	independent, linked, hardLinkCopy := gittest.NewWorkspace(t), gittest.NewWorkspace(t), gittest.NewWorkspace(t)
	for _, root := range []string{independent, linked, hardLinkCopy} {
		installedFID(t, env, root, installed, "--json", "init", "--prefix", "IND").expectExit(t, 0)
	}
	// A supported Git directory alias must still refuse a linked member.
	moveAcceptanceGitDirectory(t, linked, true)
	separate, symlinked := gittest.NewWorkspace(t), gittest.NewWorkspace(t)
	for _, row := range []struct {
		root    string
		symlink bool
	}{
		{separate, false},
		{symlinked, true},
	} {
		installedFID(t, env, row.root, installed, "--json", "init", "--prefix", "IND").expectExit(t, 0)
		moveAcceptanceGitDirectory(t, row.root, row.symlink)
	}
	linkedJournal := filepath.Join(config.LedgerDir(linked), config.JournalDirName)
	if err := os.RemoveAll(linkedJournal); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sharedJournal, linkedJournal); err != nil {
		t.Fatal(err)
	}
	protectedProjection := filepath.Join(ledger, config.DatabaseFileName)
	hardLinkProjection := filepath.Join(config.LedgerDir(hardLinkCopy), config.DatabaseFileName)
	if err := os.Remove(hardLinkProjection); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(protectedProjection, hardLinkProjection); err != nil {
		t.Fatal(err)
	}
	installedFID(t, env, t.TempDir(), installed, "--json", "maintenance", "accept-build", "--protect", journey.workspace).expectExit(t, 0)
	p22Write(t, source, "stamp.txt", "second clean build\n")
	commitAcceptanceSources(t, source, "Second build")
	secondRevision := p22GitOutput(t, source, "rev-parse", "HEAD")
	second := buildAcceptanceFID(t, source)
	for _, root := range []string{independent, separate, symlinked} {
		installedFID(t, env, root, second, "--json", "status").expectExit(t, 0)
		installedFID(t, env, root, second, "--json", "rebuild").expectExit(t, 0)
	}
	journalBefore := p21JournalBytes(t, linked)
	projectionBefore := readP21File(t, hardLinkProjection)

	if err := os.Chmod(ledger, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(ledger, 0o700); err != nil {
			t.Error(err)
		}
	})
	if _, err := os.ReadDir(ledger); !errors.Is(err, os.ErrPermission) {
		if err == nil {
			t.Skip("runner can read directories with no permissions")
		}
		t.Fatal(err)
	}

	// An unreadable registered project must not block an unrelated one.
	for _, row := range []struct{ name, root string }{
		{"ordinary .git", independent},
		{"gitdir file", separate},
		{"symlinked .git", symlinked},
	} {
		t.Run(row.name, func(t *testing.T) {
			installedFID(t, env, row.root, second, "--json", "status").expectExit(t, 0)
			installedFID(t, env, row.root, second, "--json", "rebuild").expectExit(t, 0)
		})
	}
	expectBuildRefusal(t, installedFID(t, env, journey.workspace, second, "--json", "status"), revision, secondRevision)
	expectBuildRefusal(t, installedFID(t, env, linked, second, "--json", "issue", "create", "--kind", "task", "--title", "Must not append",
		"--actor", "human:mark", "--idempotency-key", "unavailable-root"), revision, secondRevision)
	run := installedFID(t, env, hardLinkCopy, second, "--json", "rebuild")
	run.expectExit(t, 4)
	if !strings.Contains(run.stderr.String(), "accepted-build-unavailable") && !strings.Contains(run.stderr.String(), "unaccepted-build") {
		t.Fatalf("uncertain hard link was not refused by the build guard: %s", run.stderr.String())
	}
	if !bytes.Equal(journalBefore, p21JournalBytes(t, linked)) || !bytes.Equal(projectionBefore, readP21File(t, hardLinkProjection)) {
		t.Fatal("commands changed the protected journal or projection")
	}
}

// Move an initialized project's Git directory outside its worktree. Git
// supports both a gitdir file and a symlink referring to that directory.
func moveAcceptanceGitDirectory(t *testing.T, root string, symlink bool) {
	t.Helper()
	dotGit := filepath.Join(root, ".git")
	separate := filepath.Join(t.TempDir(), "repository.git")
	if err := os.Rename(dotGit, separate); err != nil {
		t.Fatal(err)
	}
	if symlink {
		if err := os.Symlink(separate, dotGit); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(dotGit, []byte("gitdir: "+separate+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Installation discovers a shared ledger from the chosen worktree, but
// must never trust a stale worktree's backup folder ID over that ledger.
func assertStaleWorktreeRegistrationRefused(t *testing.T, journey backupJourney, binary, outside, id string) {
	t.Helper()
	linked := gittest.AddWorktree(t, journey.workspace)
	stale := "project-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	p22Write(t, linked, config.ProjectIdentityFileName, "[project]\nid = \""+stale+"\"\n")
	recordPath := filepath.Join(filepath.Dir(journey.configPath), "accepted-build.json")
	before, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	run := installedFID(t, journey.env, outside, binary, "--json", "maintenance", "accept-build", "--protect", linked)
	if run.exit == 0 || run.stdout.Len() != 0 || !strings.Contains(run.stderr.String(), id) || !strings.Contains(run.stderr.String(), stale) {
		t.Errorf("expected refusal naming both project IDs: %s %s", run.stdout.String(), run.stderr.String())
	}
	if after, err := os.ReadFile(recordPath); err != nil || string(after) != string(before) {
		t.Fatalf("stale worktree changed acceptance: %q, %v", after, err)
	}
}
