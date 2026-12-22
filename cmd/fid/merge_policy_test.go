package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/policy"
)

func TestRequiredGitHubChecksOriginSnapshotReplayExport(t *testing.T) {
	t.Parallel()
	root, _ := policyWorkspace(t)
	appendPolicy(t, root, "\n[merge]\nrequired_github_checks = ['quality']\nmax_behind_updates=2\n")
	policyCommit(t, root)
	runGitForTest(t, root, "remote", "add", "origin", "/nonexistent/offline-origin")
	runGitForTest(t, root, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	runGitForTest(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	claim := func() {
		t.Helper()
		decodeNext(t, executeCommandForTest(root, "--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	}
	claim()
	before := policySnapshots(t, root)
	path := filepath.Join(root, ".fid.toml")
	raw := strings.Replace(string(readWorkspaceFixtureFile(t, path)), "['quality']", "['tests', 'quality', 'tests']", 1)
	raw = strings.Replace(raw, "max_behind_updates=2", "max_behind_updates=5", 1)
	writeBackupTestFile(t, path, raw)
	claim()
	runGitForTest(t, root, "add", ".fid.toml")
	claim()
	policyCommit(t, root)
	claim()
	if len(before) != 1 || !reflect.DeepEqual(before, policySnapshots(t, root)) {
		t.Fatal("working tree, index or branch changed trusted GitHub checks")
	}
	runGitForTest(t, root, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	claim()
	before = policySnapshots(t, root)
	if len(before) != 2 || before[0].Digest == before[1].Digest {
		t.Fatalf("missing changed policy snapshot: %v", before)
	}
	for i, row := range before {
		var p policy.Effective
		if err := json.Unmarshal([]byte(row.Effective), &p); err != nil {
			t.Fatal(err)
		}
		want := []string{"quality"}
		if i == 1 {
			want = append(want, "tests")
		}
		wantCap := int64(2)
		if i == 1 {
			wantCap = 5
		}
		if p.BehindUpdateCap() != wantCap {
			t.Fatalf("snapshot lost update cap: %v", p)
		}
		if !reflect.DeepEqual(p.RequiredGitHubChecks, want) {
			t.Fatalf("snapshot lost GitHub check names: %v", p.RequiredGitHubChecks)
		}
	}
	runFIDCommand(t, root, "rebuild")
	if !reflect.DeepEqual(before, policySnapshots(t, root)) {
		t.Fatal("replay lost GitHub check snapshots")
	}
	archive, _ := exportForTest(t, root)
	archivePath := filepath.Join(t.TempDir(), "policy.zip")
	if err := os.WriteFile(archivePath, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	target := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(target, "--json", "export", "import", archivePath, "--repository", target, "--idempotency-key", "policy-import"), "export.import")
	if !reflect.DeepEqual(before, policySnapshots(t, target)) {
		t.Fatal("export/import lost GitHub check snapshots")
	}
}

func TestMergeReadinessUsesCurrentOriginPolicy(t *testing.T) {
	t.Parallel()
	f, task := mergePolicyFixture(t, "standard")
	approveMergeFixture(t, f, task, "standard")
	in := judgeInput("MERGE")
	delete(in, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, f, in, "judge", "agent:sol-judge", task), "review.record")
	read := func() map[string]any {
		t.Helper()
		shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
		return shown["merge_readiness"].(map[string]any)
	}
	before := policySnapshots(t, f.workspace)
	path := filepath.Join(f.workspace, ".fid.toml")
	raw := string(readWorkspaceFixtureFile(t, path))
	raw = strings.Replace(raw, "auto_merge = true", "auto_merge = false", 1)
	raw = strings.Replace(raw, "['quality']", "[]", 1)
	writeBackupTestFile(t, path, raw)
	if got := read(); got["ready"] != true {
		t.Fatalf("working-tree policy affected readiness: %v", got)
	}
	runGitForTest(t, f.workspace, "add", ".fid.toml")
	if got := read(); got["ready"] != true {
		t.Fatalf("index policy affected readiness: %v", got)
	}
	policyCommit(t, f.workspace)
	if got := read(); got["ready"] != true {
		t.Fatalf("branch policy affected readiness: %v", got)
	}
	runGitForTest(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	got := read()
	want := []any{"auto-merge-disabled", "github-checks-not-configured", "base-not-current"}
	if got["ready"] != false || !reflect.DeepEqual(got["missing"], want) {
		t.Fatalf("current origin policy did not revoke delegation: %v", got)
	}
	if !reflect.DeepEqual(before, policySnapshots(t, f.workspace)) {
		t.Fatal("readiness read wrote a policy snapshot")
	}
}
