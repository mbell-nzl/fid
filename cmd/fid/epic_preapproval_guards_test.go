//go:build fid_epic_rehearsal

package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicrun"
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
		if r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true); r.err != nil {
			t.Fatalf("pre-approve: %#v", r)
		}
		assertPreApprovalPermission(t, f, epic, "current")
		changed := changePreApprovalPaths(t, f, `[".fid.toml", "internal/epicrun/**"]`, `[".fid.toml", "internal/epicwork/**"]`)
		identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", changed)
		assertPreApprovalPermission(t, f, epic, "paused", "protected paths changed")
		// A replacement that makes the changed default look like the signed policy must not preserve permission.
		identityGit(t, f.workspace, "replace", changed, original)
		assertPreApprovalPermission(t, f, epic, "paused", "protected paths changed")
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
	assertPreApprovalPermission(t, f, epic, "current")
	lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop the run"), "epic.withdraw")
	assertPreApprovalPermission(t, f, epic, "withdrawn")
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
		{"NUL", "Plan\x00text\n"},
		{"invalid UTF-8", "Plan\xfftext\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			path := "docs/brief.md"
			commitPlanDocument(t, f, path, tc.contents)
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
