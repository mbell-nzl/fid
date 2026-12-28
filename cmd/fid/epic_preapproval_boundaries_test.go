//go:build fid_epic_rehearsal

package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestPreApprovalRehearsalDirectConfirmation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, actor, reason, want string
		confirm                   func(epicwork.PreApprovalPreview) (bool, error)
		wantPrompt                bool
	}{
		{"agent", "agent:builder", "Reviewed", "person", func(epicwork.PreApprovalPreview) (bool, error) { return true, nil }, false},
		{"blank reason", "human:mark", " \t", "reason", func(epicwork.PreApprovalPreview) (bool, error) { return true, nil }, false},
		{"missing confirmation", "human:mark", "Reviewed", "interactive confirmation", nil, false},
		{"declined", "human:mark", "Reviewed", "cancelled", func(epicwork.PreApprovalPreview) (bool, error) { return false, nil }, true},
		{"confirmation failed", "human:mark", "Reviewed", "terminal write failed", func(epicwork.PreApprovalPreview) (bool, error) { return true, errors.New("terminal write failed") }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			before := startEventCount(t, f.workspace)
			prompted := false
			o := epicwork.PreApprovalOptions{Options: epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: tc.actor, Reason: tc.reason, Clock: time.Now}}
			if tc.confirm != nil {
				o.ConfirmRun = func(preview epicwork.PreApprovalPreview) (bool, error) {
					prompted = true
					return tc.confirm(preview)
				}
			}
			green := preApprovalRunner(t, f, "success")
			o.Runner = func(ctx context.Context, args, env []string) github.Result {
				if !tc.wantPrompt {
					t.Fatalf("refusal consulted GitHub: %v", args)
				}
				return green(ctx, args, env)
			}
			if _, err := epicwork.PreApprove(t.Context(), o); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("pre-approval = %v; want %q", err, tc.want)
			}
			if prompted != tc.wantPrompt || startEventCount(t, f.workspace) != before {
				t.Fatal("refusal prompted unexpectedly or wrote an event")
			}
		})
	}
}

func TestPreApprovalRehearsalWithdrawalRefusals(t *testing.T) {
	t.Parallel()
	f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	o := epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Stop the run", Clock: time.Now}
	before := startEventCount(t, f.workspace)
	if _, err := epicwork.Withdraw(o); err == nil || !strings.Contains(err.Error(), "no pre-approved run") || startEventCount(t, f.workspace) != before {
		t.Fatalf("withdrawing a missing run: %v", err)
	}
	r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if r.err != nil {
		t.Fatalf("pre-approve: %#v", r)
	}
	runID := decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)["id"].(string)
	before = startEventCount(t, f.workspace)
	for _, tc := range []struct{ actor, reason, want string }{
		{"agent:builder", "Stop the run", "person"},
		{"human:mark", " \t", "reason"},
	} {
		o.Actor, o.Reason = tc.actor, tc.reason
		if _, err := epicwork.Withdraw(o); err == nil || !strings.Contains(err.Error(), tc.want) || startEventCount(t, f.workspace) != before {
			t.Fatalf("unauthorized withdrawal by %s: %v", tc.actor, err)
		}
		assertPreApprovalPermission(t, f, epic, runID, "current")
	}
	o.Actor, o.Reason = "human:mark", "Stop the run"
	if _, err := epicwork.Withdraw(o); err != nil {
		t.Fatal(err)
	}
	assertPreApprovalPermission(t, f, epic, runID, "withdrawn")
}

func TestPreApprovalRehearsalDefaultEvidenceUnavailable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, reason string
		change       func(*testing.T, *statusFixture)
	}{
		{"default ref", "default branch policy unavailable:", func(t *testing.T, f *statusFixture) {
			identityGit(t, f.workspace, "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
		}},
		{"policy fallback", "default branch policy unavailable", func(t *testing.T, f *statusFixture) {
			identityGit(t, f.workspace, "rm", ".fid.toml")
			identityGit(t, f.workspace, "commit", "-m", "Remove policy from default")
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
		}},
		{"origin unavailable", "origin repository changed or unavailable", func(t *testing.T, f *statusFixture) {
			identityGit(t, f.workspace, "remote", "set-url", "origin", "/tmp/not-a-GitHub-repository")
		}},
		{"document unavailable", "plan documents unavailable:", func(t *testing.T, f *statusFixture) {
			identityGit(t, f.workspace, "rm", "docs/brief.md")
			runGitForTest(t, f.workspace, "commit", "-m", "Replace brief with a directory")
			commitPlanDocument(t, f, "docs/brief.md/entry", "Not the linked document\n")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			commitPlanDocument(t, f, "docs/brief.md", "Original committed brief\n")
			lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", "docs/brief.md", "--actor", "human:mark", "--idempotency-key", "brief"), "issue.update")
			r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if r.err != nil {
				t.Fatalf("pre-approve: %#v", r)
			}
			runID := decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)["id"].(string)
			assertPreApprovalPermission(t, f, epic, runID, "current")
			tc.change(t, f)
			// The permission query itself must fail closed even if reporting
			// cannot open the workspace after its default policy is removed.
			q, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = q.Close() }()
			if _, err := epicrun.RequireCurrent(q, f.workspace, epic, runID); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("permission with unavailable evidence: %v; want %q", err, tc.reason)
			}
		})
	}
}

func TestPreApprovalRehearsalDoneEpic(t *testing.T) {
	t.Parallel()
	for _, when := range []string{"before", "after"} {
		t.Run(when, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			lifecycleResult(t, f.run("--json", "issue", "transition", task, "--to", "cancelled", "--actor", "human:mark", "--reason", "No work needed", "--idempotency-key", "cancel-child"), "issue.transition")
			approveTestEpic(t, f, epic)
			lifecycleResult(t, f.runWithEpicTerminals("--json", "epic", "validation", "pass", epic, "V1", "--actor", "human:mark", "--reason", "Reviewed the evidence", "--idempotency-key", "pass"), "epic.validation.pass")
			runner := preApprovalRunner(t, f, "success")
			var runID string
			if when == "after" {
				r := runPreApproval(f, runner, "human:mark", epic, epic+"\n", true, true)
				if r.err != nil {
					t.Fatalf("pre-approve: %#v", r)
				}
				runID = decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)["id"].(string)
				assertPreApprovalPermission(t, f, epic, runID, "current")
			}
			lifecycleResult(t, f.run("--json", "done", epic, "--actor", "human:mark", "--reason", "Finished"), "task.done")
			if when == "after" {
				assertPreApprovalPermission(t, f, epic, runID, "paused", "epic is done")
			} else {
				before := startEventCount(t, f.workspace)
				r := runPreApproval(f, runner, "human:mark", epic, epic+"\n", true, true)
				if r.err == nil || !strings.Contains(r.stderr, "pre-approval requires an open epic") || strings.Contains(r.stderr, "Type "+epic+" to pre-approve") || startEventCount(t, f.workspace) != before {
					t.Fatalf("done epic pre-approval: %#v", r)
				}
			}
		})
	}
}

func TestPreApprovalRehearsalMissingRun(t *testing.T) {
	t.Parallel()
	f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	if _, err := epicrun.RequireCurrent(q, f.workspace, epic, "EPR-missing"); err == nil || !strings.Contains(err.Error(), "epic run is missing or has changed") {
		t.Fatalf("missing run permission: %v", err)
	}
}

func TestPreApprovalRehearsalMissingLedger(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	o := epicwork.PreApprovalOptions{Options: epicwork.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, EpicID: "FID-missing", Actor: "human:mark", Reason: "Reviewed", Clock: time.Now},
		Runner: func(context.Context, []string, []string) github.Result {
			t.Fatal("missing ledger reached GitHub")
			return github.Result{}
		},
		ConfirmRun: func(epicwork.PreApprovalPreview) (bool, error) {
			t.Fatal("missing ledger reached confirmation")
			return false, nil
		}}
	if _, err := epicwork.PreApprove(t.Context(), o); err == nil {
		t.Fatal("pre-approval succeeded without a ledger")
	}
}
