package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func setSeparateReviewPolicy(t *testing.T, f *statusFixture, off bool) {
	t.Helper()
	path := filepath.Join(f.workspace, ".fid.toml")
	raw := string(readWorkspaceFixtureFile(t, path))
	raw = strings.ReplaceAll(raw, "\nseparate_review = false", "")
	if off {
		raw = strings.Replace(raw, "[lanes.assured]", "[lanes.assured]\nseparate_review = false", 1)
	}
	writeBackupTestFile(t, path, raw)
	runGitForTest(t, f.workspace, "add", ".fid.toml")
	runGitForTest(t, f.workspace, "commit", "--allow-empty", "-m", "Set project review count")
	runGitForTest(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
}

func TestSeparateReviewPolicyFrozenAtHandoff(t *testing.T) {
	t.Parallel()
	for _, off := range []bool{false, true} {
		t.Run(map[bool]string{false: "enabled then disabled", true: "disabled then enabled"}[off], func(t *testing.T) {
			t.Parallel()
			now := time.Now().Add(time.Minute)
			f, task := canonicalReviewFixtureWithClock(t, "assured", false, func() time.Time { return now }, func(f *statusFixture) { setSeparateReviewPolicy(t, f, off) })
			lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
			setSeparateReviewPolicy(t, f, !off)
			// Read today's policy and record its change through a policy-consuming
			// command; the existing hand-off must still use its own snapshot.
			lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:observer", "--model", "claude/opus-5.5"), "next.claim")
			conn, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			s, err := doneeval.GatherReviews(f.workspace, conn, task, nil)
			if err != nil {
				t.Fatal(err)
			}
			if s.Policy.Lanes["assured"].SeparateReviewRequired() == off {
				t.Fatal("hand-off review policy changed")
			}
			work := doneeval.DueReview(s)
			if (work == nil) != off || work != nil && work.Stream != "separate" {
				t.Fatalf("due review=%+v", work)
			}
			shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			if (shown["no_separate_review"] == true) != off {
				t.Fatalf("show used today's policy: %v", shown)
			}
			preview := approveForTest(f, task, "no\n", true)
			if preview.err != nil || strings.Contains(preview.stderr, "no separate review") != off {
				t.Fatalf("preview=%+v", preview)
			}
		})
	}
}

func TestSeparateReviewOriginSnapshotReplayExport(t *testing.T) {
	t.Parallel()
	root, _ := policyWorkspace(t)
	appendPolicy(t, root, "\n[lanes.assured]\nseparate_review = false\n")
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
	if len(before) != 1 {
		t.Fatal(before)
	}
	path := filepath.Join(root, ".fid.toml")
	raw := strings.Replace(string(readWorkspaceFixtureFile(t, path)), "separate_review = false", "separate_review = true", 1)
	writeBackupTestFile(t, path, raw)
	runGitForTest(t, root, "add", ".fid.toml")
	claim()
	policyCommit(t, root)
	claim()
	if !reflect.DeepEqual(before, policySnapshots(t, root)) {
		t.Fatal("working tree, index or branch changed trusted policy")
	}
	runGitForTest(t, root, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	claim()
	before = policySnapshots(t, root)
	if len(before) != 2 || before[0].Digest == before[1].Digest {
		t.Fatalf("missing changed snapshot: %v", before)
	}
	for i, row := range before {
		var p policy.Effective
		if err := json.Unmarshal([]byte(row.Effective), &p); err != nil {
			t.Fatal(err)
		}
		if p.Lanes["assured"].SeparateReviewRequired() != (i == 1) {
			t.Fatal("snapshot lost setting")
		}
	}
	runFIDCommand(t, root, "rebuild")
	if !reflect.DeepEqual(before, policySnapshots(t, root)) {
		t.Fatal("replay lost snapshots")
	}
	archive, _ := exportForTest(t, root)
	archivePath := filepath.Join(t.TempDir(), "policy.zip")
	if err := os.WriteFile(archivePath, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	target := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(target, "--json", "export", "import", archivePath, "--repository", target, "--idempotency-key", "policy-import"), "export.import")
	if !reflect.DeepEqual(before, policySnapshots(t, target)) {
		t.Fatal("export/import lost snapshots")
	}
}
