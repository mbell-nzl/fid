package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestDefaultBehindUpdateLimit(t *testing.T) {
	t.Parallel()
	for _, lane := range []string{"standard", "assured"} {
		t.Run(lane, func(t *testing.T) {
			t.Parallel()
			f, task, _ := behindJudgeFixtureForLane(t, lane)
			for i := range 3 {
				behindJudgeUpdate(t, f, task, i, false)
			}
			advanceBehindDefault(t, f, "after cap")
			openRunner := f.nextRunner
			if lane == "assured" {
				f.nextRunner = func(_ context.Context, _, _ []string) github.Result {
					t.Error("a capped update contacted GitHub")
					return github.Result{ExitCode: 1, Stderr: []byte("offline fixture")}
				}
			}
			assertBehindCapped(t, f, task, true)
			f.nextRunner = openRunner
			if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
				t.Fatal(err)
			}
			assertBehindCapped(t, f, task, true)
			lifecycleResult(t, f.run("--json", "rework", "allow", task, "--rounds", "1", "--actor", "human:mark", "--reason", "One more clean update"), "task.rework-allow")
			assertBehindCapped(t, f, task, false)
			behindJudgeUpdate(t, f, task, 4, false)
			advanceBehindDefault(t, f, "allowed cap")
			assertBehindCapped(t, f, task, true)
		})
	}
}

func advanceBehindDefault(t *testing.T, f *statusFixture, text string) {
	t.Helper()
	other := gittest.AddWorktree(t, f.workspace)
	runGitForTest(t, other, "checkout", "--detach", "origin/trunk")
	writeBackupTestFile(t, filepath.Join(other, "default-other.txt"), text+"\n")
	runGitForTest(t, other, "add", ".")
	runGitForTest(t, other, "commit", "-m", "Advance default for bound")
	runGitForTest(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
}

func assertBehindCapped(t *testing.T, f *statusFixture, task string, capped bool) {
	t.Helper()
	before := startEventCount(t, f.workspace)
	for _, claim := range []bool{false, true} {
		args := []string{"--json", "next", "--actor", "agent:builder"}
		op := "next.get"
		if claim {
			if !capped {
				continue
			}
			args = append(args, "--claim", "--model", "codex/gpt-6.1-sol")
			op = "next.claim"
		}
		got, _ := lifecycleResult(t, f.run(args...), op)
		if capped {
			if got["kind"] != "none" || got["waiting"].(map[string]any)["kind"] != "default-behind-cap" {
				t.Fatalf("not capped: %v", got)
			}
		} else if got["kind"] != "rework" {
			t.Fatalf("allowance did not release update: %v", got)
		}
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("cap observation wrote ledger")
	}
	got := f.run("next", "--explain")
	status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
	if capped && (!strings.Contains(got.stdout, "clean default-behind updates") || !strings.Contains(got.stdout, "fid rework allow")) {
		t.Fatalf("missing cap explanation: %+v", got)
	}
	if strings.Contains(fmt.Sprint(status["needs_you"]), "default-behind-cap") != capped {
		t.Fatalf("status cap: %v", status)
	}
	if capped && !strings.Contains(fmt.Sprint(status["needs_you"]), "fid rework allow "+task) {
		t.Fatalf("missing action: %v", status)
	}
}

func TestDefaultBehindFingerprintObservation(t *testing.T) {
	t.Parallel()
	f, _, _ := behindJudgeFixture(t)
	advanceBehindDefault(t, f, "fingerprint observation")
	lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	assertUnchanged := func(want bool) {
		t.Helper()
		got, _ := lifecycleResult(t, f.run("--json", "next"), "next.get")
		if got["rework_fingerprint_unchanged"] != want {
			t.Fatalf("unchanged want %t: %v", want, got)
		}
	}
	assertUnchanged(false)
	runGitForTest(t, f.workspace, "merge", "--no-edit", "origin/trunk")
	assertUnchanged(true)
	writeBackupTestFile(t, filepath.Join(f.workspace, "edited.txt"), "Edited task\n")
	runGitForTest(t, f.workspace, "add", "edited.txt")
	runGitForTest(t, f.workspace, "commit", "-m", "Edit task after merge")
	assertUnchanged(false)
}

func TestDefaultBehindLimitTrustsOrigin(t *testing.T) {
	t.Parallel()
	f, task, _ := behindJudgeFixture(t)
	behindJudgeUpdate(t, f, task, 0, false)
	other := gittest.AddWorktree(t, f.workspace)
	runGitForTest(t, other, "checkout", "--detach", "origin/trunk")
	path := filepath.Join(other, ".fid.toml")
	raw := strings.Replace(string(readWorkspaceFixtureFile(t, path)), "[merge]", "[merge]\nmax_behind_updates=1", 1)
	writeBackupTestFile(t, path, raw)
	runGitForTest(t, other, "add", ".fid.toml")
	runGitForTest(t, other, "commit", "-m", "Bound updates to one")
	runGitForTest(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	// A worktree/index/branch edit cannot lift the bound trusted from origin.
	path = filepath.Join(f.workspace, ".fid.toml")
	raw = strings.Replace(string(readWorkspaceFixtureFile(t, path)), "[merge]", "[merge]\nmax_behind_updates=99", 1)
	writeBackupTestFile(t, path, raw)
	assertBehindCapped(t, f, task, true)
	runGitForTest(t, f.workspace, "add", ".fid.toml")
	assertBehindCapped(t, f, task, true)
	runGitForTest(t, f.workspace, "commit", "-m", "Untrusted branch cap")
	assertBehindCapped(t, f, task, true)
}
