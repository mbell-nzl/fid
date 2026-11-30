package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/mbell-nzl/fid/internal/bootstrap"
	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/holdwork"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/next"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

type fixture struct {
	project, builder, epic, task string
}

func stage(dir string, now time.Time) (fixture, error) {
	clock := func() time.Time { return now.Add(-holds.Lifetime - 5*time.Minute) }
	f := fixture{project: filepath.Join(dir, "project"), builder: filepath.Join(dir, "builder")}
	if err := git(dir, "init", "-q", "--template=", "--initial-branch=main", f.project); err != nil {
		return f, err
	}
	if _, err := bootstrap.InitializeWorkspace(bootstrap.InitOptions{Clock: clock, WorkspaceRoot: f.project, MigrationsFS: fidmigrations.FS}); err != nil {
		return f, err
	}
	if err := configureProject(f.project); err != nil {
		return f, err
	}
	if err := f.createWork(clock); err != nil {
		return f, err
	}
	if err := git(f.project, "worktree", "add", "-qb", "builder-greeting", f.builder); err != nil {
		return f, err
	}
	if err := f.startBuilder(clock); err != nil {
		return f, err
	}
	if err := writeFile(filepath.Join(f.builder, "greeting.txt"), "Hello from the builder.\n"); err != nil {
		return f, err
	}
	if err := commit(f.builder, "Begin the greeting"); err != nil {
		return f, err
	}
	if err := writeFile(filepath.Join(f.builder, "greeting.txt"), "Hello from the builder.\nWork in progress: add the recipient's name.\n"); err != nil {
		return f, err
	}
	return f, configureBackup(dir)
}

func configureProject(root string) error {
	path := filepath.Join(root, ".fid.toml")
	contents, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// This policy belongs only to the throwaway project. No checks or reviews
	// need configuration during V1, and no external repository is consulted.
	contents = append(contents, []byte("\n[lanes.routine]\nchecks = []\n[lanes.standard]\nchecks = []\n[lanes.assured]\nchecks = []\n[review]\ntest_adequacy = []\n")...)
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		return err
	}
	if err := commit(root, "Initialize the fixture project"); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"remote", "add", "origin", root},
		{"update-ref", "refs/remotes/origin/main", "HEAD"},
		{"symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main"},
	} {
		if err := git(root, args...); err != nil {
			return err
		}
	}
	return nil
}

func (f *fixture) createWork(clock func() time.Time) error {
	epic, err := issues.Create(issues.CreateOptions{Clock: clock, WorkspaceRoot: f.project, MigrationsFS: fidmigrations.FS, Kind: "epic", Title: "A friendly greeting", Scheduling: "sequential", Actor: "human:fixture", IdempotencyKey: "epic"})
	if err != nil {
		return err
	}
	f.epic = epic.ID
	lane := "standard"
	for i, title := range []string{"Finish the greeting", "Add a farewell", "Document the greetings"} {
		sequence := i + 1
		task, err := issues.Create(issues.CreateOptions{Clock: clock, WorkspaceRoot: f.project, MigrationsFS: fidmigrations.FS, Kind: "task", Title: title, Lane: &lane, ParentID: &f.epic, Sequence: &sequence, Actor: "human:fixture", IdempotencyKey: fmt.Sprintf("task-%d", sequence)})
		if err != nil {
			return err
		}
		if i == 0 {
			f.task = task.ID
		}
	}
	_, err = epicwork.Approve(epicwork.Options{Clock: clock, WorkspaceRoot: f.project, MigrationsFS: fidmigrations.FS, EpicID: f.epic, Actor: "human:fixture", Reason: "Approved disposable V1 plan", Confirm: func(epicplan.Plan) (bool, error) { return true, nil }})
	return err
}

func (f fixture) startBuilder(clock func() time.Time) error {
	// No heartbeat and no park follow this start. At the real clock, the
	// last heartbeat is over an hour old and the hold has already lapsed.
	claimed, err := next.Claim(next.Options{WorkspaceRoot: f.builder, MigrationsFS: fidmigrations.FS, Actor: "agent:sol-builder", Model: "openai/gpt-6.1-sol", Clock: clock})
	if err != nil {
		return fmt.Errorf("claim builder work: %w", err)
	}
	if claimed.Hold == nil || claimed.Task == nil || claimed.Task.ID != f.task {
		return fmt.Errorf("fixture builder did not claim the first task")
	}
	_, err = holdwork.Start(holdwork.Options{WorkspaceRoot: f.builder, MigrationsFS: fidmigrations.FS, HoldID: claimed.Hold.ID, Actor: "agent:sol-builder", IdempotencyKey: "start", Clock: clock})
	return err
}

func configureBackup(dir string) error {
	target := filepath.Join(dir, "backup.git")
	if err := git(dir, "init", "-q", "--bare", "--template=", "--initial-branch=main", target); err != nil {
		return err
	}
	// A target plus a recent genesis needs no action. Leave the bare target
	// empty: fixture setup never clones, fetches or pushes, even locally.
	return config.SetBackupTarget(filepath.Join(dir, "config", "fid", "config.toml"), target)
}

func commit(root, message string) error {
	if err := git(root, "add", "."); err != nil {
		return err
	}
	return git(root, "-c", "user.name=fid V1 fixture", "-c", "user.email=fixture@fid.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", message)
}

func git(root string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %v: %w\n%s", args, err, output)
	}
	return nil
}

func writeFile(path, contents string) error {
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		return fmt.Errorf("write fixture file: %w", err)
	}
	return nil
}
