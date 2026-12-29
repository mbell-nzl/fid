//go:build fid_epic_rehearsal

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalDefaultBranchCollision(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	branch := "epic/" + epic
	commit := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/trunk"))
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/"+branch, commit)
	identityGit(t, f.workspace, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+branch)
	before := startEventCount(t, f.workspace)
	refused := runPreApproval(f, func(context.Context, []string, []string) github.Result {
		t.Fatal("colliding default branch reached GitHub")
		return github.Result{}
	}, "human:mark", epic, epic+"\n", true, true)
	if refused.err == nil || !strings.Contains(refused.stderr, "default branch") ||
		!strings.Contains(refused.stderr, branch) || strings.Contains(refused.stderr, "Type "+epic+" to pre-approve") ||
		startEventCount(t, f.workspace) != before {
		t.Fatalf("colliding branch approval = %#v", refused)
	}

	// A separate branch at exactly the same commit is valid.
	identityGit(t, f.workspace, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("distinct branches at the same commit: %#v", approved)
	}
	runID := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)["id"].(string)
	assertPreApprovalPermission(t, f, epic, runID, "current")

	// If the locally known default changes, even to the same commit, a
	// previously valid run must stop. Then model a colliding older record
	// already present in the projection, with otherwise matching evidence.
	identityGit(t, f.workspace, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+branch)
	assertPreApprovalPermission(t, f, epic, runID, "paused", "default branch changed")
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	tx, err := q.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`UPDATE epic_runs SET record_json=json_set(record_json, '$.base.ref', ?, '$.ci[0].head_branch', ?) WHERE id=?`, "origin/"+branch, branch, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := epicrun.RequireCurrent(tx, f.workspace, epic, runID); err == nil || !strings.Contains(err.Error(), branch) {
		t.Fatalf("colliding record granted current permission: %v", err)
	}
	if run, err := epicrun.ForTask(tx, task); err == nil || !strings.Contains(err.Error(), branch) {
		t.Fatalf("colliding record permitted task routing: %v, %v", run, err)
	}
}

// The local tracking ref can remain on trunk after the hosting service has
// made the epic branch its default. Green push CI and a matching trunk tip
// alone cannot establish a safe target.
func TestPreApprovalRehearsalRemoteDefaultCollision(t *testing.T) {
	t.Parallel()
	for _, changeAfterPrompt := range []bool{false, true} {
		name := "before-preview"
		if changeAfterPrompt {
			name = "after-confirmation"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			branch := "epic/" + epic
			green := preApprovalRunner(t, f, "success")
			observations := 0
			runner := func(ctx context.Context, args, env []string) github.Result {
				if len(args) > 5 && args[0] == "api" && args[5] == "repos/example/practice" {
					observations++
					if changeAfterPrompt && observations == 1 {
						return practiceDefaultBranch("trunk")
					}
					return practiceDefaultBranch(branch)
				}
				return green(ctx, args, env)
			}
			before := startEventCount(t, f.workspace)
			refused := runPreApproval(f, runner, "human:mark", epic, epic+"\n", true, true)
			if refused.err == nil || !strings.Contains(refused.stderr, "default branch") ||
				!strings.Contains(refused.stderr, branch) || startEventCount(t, f.workspace) != before {
				t.Fatalf("pre-approval with stale local default ref = %#v", refused)
			}
			prompted := strings.Contains(refused.stderr, "Type "+epic+" to pre-approve")
			if prompted != changeAfterPrompt {
				t.Fatalf("confirmation prompt present = %t, want %t", prompted, changeAfterPrompt)
			}
		})
	}
}

func practiceDefaultBranch(branch string) github.Result {
	raw, err := json.Marshal(map[string]string{"full_name": "example/practice", "default_branch": branch})
	return github.Result{Stdout: raw, Err: err}
}
