//go:build fid_epic_rehearsal

package main

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func changePreApprovalPaths(t *testing.T, f *statusFixture, oldPaths, newPaths string) string {
	t.Helper()
	path := filepath.Join(f.workspace, ".fid.toml")
	oldPolicy := string(mustReadCommandFile(t, path))
	newPolicy := strings.Replace(oldPolicy, "protected_paths = "+oldPaths, "protected_paths = "+newPaths, 1)
	if oldPolicy == newPolicy {
		t.Fatal("fixture protected paths did not change")
	}
	writeBackupTestFile(t, path, newPolicy)
	return policyCommit(t, f.workspace)
}

func TestPreApprovalRehearsalReplacementPolicy(t *testing.T) {
	t.Parallel()
	t.Run("preview", func(t *testing.T) {
		t.Parallel()
		f, epic, _ := preApprovalFixture(t, "sequential", `["internal/epicrun/**"]`, "")
		original := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/trunk"))
		replacement := changePreApprovalPaths(t, f, `["internal/epicrun/**"]`, `[".fid.toml"]`)
		identityGit(t, f.workspace, "replace", original, replacement)
		before := startEventCount(t, f.workspace)
		r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
		if r.err == nil || !strings.Contains(r.stderr, "epic.protected_paths must protect .fid.toml itself") || startEventCount(t, f.workspace) != before {
			t.Fatalf("replacement policy affected pre-approval: %#v", r)
		}
	})
	t.Run("currency", func(t *testing.T) {
		t.Parallel()
		f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml", "internal/epicrun/**"]`, "")
		original := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/trunk"))
		r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
		if r.err != nil {
			t.Fatalf("pre-approve: %#v", r)
		}
		runID := decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)["id"].(string)
		assertPreApprovalPermission(t, f, epic, runID, "current")
		changed := changePreApprovalPaths(t, f, `[".fid.toml", "internal/epicrun/**"]`, `[".fid.toml", "internal/epicwork/**"]`)
		identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", changed)
		assertPreApprovalPermission(t, f, epic, runID, "paused", "protected paths changed")
		// A replacement that makes the changed default look like the signed policy must not preserve permission.
		identityGit(t, f.workspace, "replace", changed, original)
		assertPreApprovalPermission(t, f, epic, runID, "paused", "protected paths changed")
	})
}

func TestPreApprovalRehearsalWithdrawnRunCannotRegainPermission(t *testing.T) {
	t.Parallel()
	f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	approve := func() string {
		t.Helper()
		r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
		if r.err != nil {
			t.Fatalf("pre-approve: %#v", r)
		}
		return decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)["id"].(string)
	}
	oldID := approve()
	assertPreApprovalPermission(t, f, epic, oldID, "current")
	lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop the run"), "epic.withdraw")
	assertPreApprovalPermission(t, f, epic, oldID, "withdrawn")
	newID := approve()
	if newID == oldID {
		t.Fatalf("re-approval reused withdrawn run ID %s", oldID)
	}
	assertOnlyNewRun := func() {
		t.Helper()
		q, err := reviewwork.OpenProjection(f.workspace)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = q.Close() }()
		if _, err := epicrun.RequireCurrent(q, f.workspace, epic, oldID); err == nil || !strings.Contains(err.Error(), "epic run is missing or has changed") {
			t.Fatalf("withdrawn run %s regained permission: %v", oldID, err)
		}
		if got, err := epicrun.RequireCurrent(q, f.workspace, epic, newID); err != nil || got.ID != newID {
			t.Fatalf("new run %s denied: %+v, %v", newID, got, err)
		}
	}
	assertOnlyNewRun()
	if r := f.run("rebuild"); r.err != nil {
		t.Fatalf("rebuild: %#v", r)
	}
	assertOnlyNewRun()
}

func TestPreApprovalRehearsalUnreadableBrief(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, contents string }{
		{"missing", ""},
		{"NUL", "Plan\x00text\n"},
		{"invalid UTF-8", "Plan\xfftext\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			path := "docs/brief.md"
			if tc.name != "missing" {
				commitPlanDocument(t, f, path, tc.contents)
			}
			lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "brief"), "issue.update")
			before := snapshotWorkspacePersistence(t, f.workspace)
			r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if r.err == nil || !strings.Contains(r.stderr, "pre-approval requires readable, committed plan document "+path) || strings.Contains(r.stderr, "Type "+epic+" to pre-approve") {
				t.Fatalf("unreadable brief reached confirmation: %#v", r)
			}
			if after := snapshotWorkspacePersistence(t, f.workspace); !reflect.DeepEqual(after.journal, before.journal) {
				t.Fatal("unreadable brief changed the journal")
			}
		})
	}
}

func TestPreApprovalRehearsalRepositoryChanges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, reason string
		change       func(*testing.T, *statusFixture, string)
	}{
		{"origin", "origin repository changed or unavailable", func(t *testing.T, f *statusFixture, _ string) {
			identityGit(t, f.workspace, "remote", "set-url", "origin", "https://github.com/example/other.git")
		}},
		{"default branch", "default branch changed", func(t *testing.T, f *statusFixture, commit string) {
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/other", commit)
			identityGit(t, f.workspace, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/other")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if r.err != nil {
				t.Fatalf("pre-approve: %#v", r)
			}
			runID := decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)["id"].(string)
			assertPreApprovalPermission(t, f, epic, runID, "current")
			commit := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/HEAD"))
			tc.change(t, f, commit)
			if got := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/HEAD")); got != commit {
				t.Fatalf("fixture changed starting commit: %s != %s", got, commit)
			}
			assertPreApprovalPermission(t, f, epic, runID, "paused", tc.reason)
			addPlanCriterion(t, f, task, "Changed requirement", 1)
			assertReapprovalStatus(t, f, epic, "the run's repository or default branch changed; send the epic back for a fix, or refuse it", "fid epic pre-approve "+epic)
			before := snapshotWorkspacePersistence(t, f.workspace)
			noGitHub := func(_ context.Context, args, _ []string) github.Result {
				t.Fatalf("re-approval with a changed repository or branch reached GitHub: %s", strings.Join(args, " "))
				return github.Result{}
			}
			r = runPreApproval(f, noGitHub, "human:mark", epic, epic+"\n", true, true)
			if r.err == nil || !strings.Contains(r.stderr, "the run's repository or default branch changed") ||
				strings.Contains(r.stderr, "Type "+epic+" to re-approve") || strings.Contains(r.stderr, "Type "+epic+" to pre-approve") {
				t.Fatalf("changed run identity reached confirmation: %#v", r)
			}
			if after := snapshotWorkspacePersistence(t, f.workspace); !reflect.DeepEqual(after.journal, before.journal) {
				t.Fatal("refused re-approval changed the journal")
			}
		})
	}
}

func TestPreApprovalRehearsalReviewRecipe(t *testing.T) {
	t.Parallel()
	f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	const path = "docs/check.md"
	const original = "Read the committed review recipe"
	commitPlanDocument(t, f, path, original+"\n")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Review the outcome", "--verifier", "review:code", "--recipe", path, "--actor", "human:mark", "--idempotency-key", "review-recipe"), "epic.validation.add")
	r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if r.err != nil {
		t.Fatalf("pre-approve: %#v", r)
	}
	preview, _, prompt := strings.Cut(r.stderr, "Type "+epic+" to pre-approve")
	if !prompt || !strings.Contains(preview, original) {
		t.Errorf("review recipe absent from preview before confirmation: %s", r.stderr)
	}
	runID := decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)["id"].(string)
	assertPreApprovalPermission(t, f, epic, runID, "current")
	commitPlanDocument(t, f, path, "Changed committed review recipe\n")
	assertPreApprovalPermission(t, f, epic, runID, "paused", "V2 "+path+" document changed")
}

func TestPreApprovalRehearsalEpicCancellation(t *testing.T) {
	t.Parallel()
	t.Run("before approval", func(t *testing.T) {
		t.Parallel()
		f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
		lifecycleResult(t, f.run("--json", "issue", "transition", epic, "--to", "cancelled", "--actor", "human:mark", "--reason", "Cancel epic", "--idempotency-key", "cancel"), "issue.transition")
		before := startEventCount(t, f.workspace)
		r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
		if r.err == nil || !strings.Contains(r.stderr, "pre-approval requires an open epic") || strings.Contains(r.stderr, "Type "+epic+" to pre-approve") || startEventCount(t, f.workspace) != before {
			t.Fatalf("cancelled epic pre-approval: %#v", r)
		}
	})
	t.Run("after approval", func(t *testing.T) {
		t.Parallel()
		f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
		r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
		if r.err != nil {
			t.Fatalf("pre-approve: %#v", r)
		}
		runID := decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)["id"].(string)
		assertPreApprovalPermission(t, f, epic, runID, "current")
		lifecycleResult(t, f.run("--json", "issue", "transition", epic, "--to", "cancelled", "--actor", "human:mark", "--reason", "Cancel epic", "--idempotency-key", "cancel"), "issue.transition")
		assertPreApprovalPermission(t, f, epic, runID, "paused", "epic is cancelled")
	})
}
