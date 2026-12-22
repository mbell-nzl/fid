package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/policy"
)

func TestResetValidationChecksLoadFromDefaultBranchWithoutChangingLaneChecks(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	data, err := os.ReadFile("../../.fid.toml")
	if err != nil {
		t.Fatal(err)
	}
	writeBackupTestFile(t, filepath.Join(f.workspace, ".fid.toml"), string(data))
	commit := policyCommit(t, f.workspace)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", commit)
	loaded, err := policy.Load(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"two-worktree", "interrupt-scenario", "done-refusals", "approval-binding", "policy-from-main", "restore", "loop-selftest", "concurrency", "check-slots"} {
		check, exists := loaded.Effective.Checks[name]
		if !exists || !reflect.DeepEqual(check.Run, []string{"make", "check-" + name}) {
			t.Errorf("check %s = %+v, exists=%v", name, check, exists)
		}
		if check.Timeout < 5*time.Minute || !reflect.DeepEqual(check.DefinedBy, []string{".github/scripts/named_test.py", "Makefile"}) {
			t.Errorf("check %s timeout/defined_by = %+v", name, check)
		}
	}
	// Routine includes conditional integration for Markdown inputs the suite runs.
	for lane, want := range map[string][]string{
		"routine":  {"build", "fmt", "integration", "lint", "test"},
		"standard": {"build", "fmt", "integration", "lint", "test"},
		"assured":  {"build", "fmt", "integration", "lint", "test"},
	} {
		if got := loaded.Effective.Lanes[lane].Checks; !reflect.DeepEqual(got, want) {
			t.Errorf("%s checks = %v, want %v", lane, got, want)
		}
		if got, want := loaded.Effective.Lanes[lane].AutoMerge, lane != "assured"; got != want {
			t.Errorf("%s auto_merge = %v, want %v", lane, got, want)
		}
	}
	if got, want := loaded.Effective.RequiredGitHubChecks, []string{"quality"}; !reflect.DeepEqual(got, want) {
		t.Errorf("required GitHub checks = %v, want %v", got, want)
	}
	r, _ := lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "V4 resumes from fid alone", "--verifier", "check:interrupt-scenario", "--actor", "agent:builder", "--idempotency-key", "v4"), "epic.validation.add")
	if r["validation"].(map[string]any)["verifier"] != "check:interrupt-scenario" {
		t.Fatalf("validation = %v", r)
	}
}
