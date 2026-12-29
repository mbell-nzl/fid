package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mergePolicyFixture(t *testing.T, lane string, change ...func(string) string) (*statusFixture, string) {
	t.Helper()
	f := newLifecycleFixture(t)
	f.clock = time.Now
	path := filepath.Join(f.workspace, ".fid.toml")
	raw := string(readWorkspaceFixtureFile(t, path)) + "\n[merge]\nrequired_github_checks = ['quality']\n"
	if lane != "assured" {
		raw = strings.Replace(raw, "[lanes."+lane+"]", "[lanes."+lane+"]\nauto_merge = true", 1)
	}
	if lane == "routine" {
		raw = strings.Replace(raw, "[lanes.routine]", "[lanes.routine]\npaths = ['**/*.md']", 1)
	}
	for _, transform := range change {
		raw = transform(raw)
	}
	writeBackupTestFile(t, path, raw)
	policyCommit(t, f.workspace)
	runGitForTest(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Merge readiness", "--lane", lane, "--actor", "human:mark", "--idempotency-key", "create"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	taken, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold := taken["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	runGitForTest(t, f.workspace, "checkout", "-b", "task")
	writeBackupTestFile(t, filepath.Join(f.workspace, "notes.md"), "review this change\n")
	runGitForTest(t, f.workspace, "add", "notes.md")
	runGitForTest(t, f.workspace, "commit", "-m", "Task change")
	reviewHandoffTask(t, f, "first-handoff", task)
	return f, task
}

func approveMergeFixture(t *testing.T, f *statusFixture, task, lane string) {
	t.Helper()
	if lane != "routine" {
		lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "primary", "human:courier", task), "review.record")
	}
	if lane == "assured" {
		in := reviewInput()
		in["stream"] = "separate"
		in["reviewer"].(map[string]any)["session_id"] = "separate-session"
		lifecycleResult(t, recordReviewTask(t, f, in, "separate", "human:courier", task), "review.record")
	}
}

func TestShowMergeReadiness(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, lane, missing string }{
		{"ready routine", "routine", ""},
		{"ready standard", "standard", ""},
		{"lane raised", "routine", "lane-changed"},
		{"disabled", "standard", "auto-merge-disabled"},
		{"assured", "assured", "assured-lane"},
		{"checks unset", "standard", "github-checks-not-configured"},
		{"checks empty", "standard", "github-checks-not-configured"},
		{"judge missing", "standard", "judge-not-merge"},
		{"judge hold", "standard", "judge-not-merge"},
		{"merge hold", "standard", "merge-held"},
		{"base behind", "standard", "base-not-current"},
		{"fingerprint unavailable", "routine", "reviews-not-approved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, task := mergePolicyFixture(t, tc.lane, func(raw string) string {
				switch tc.name {
				case "lane raised":
					return strings.Replace(raw, "[lanes.standard]", "[lanes.standard]\nauto_merge = true", 1)
				case "disabled":
					return strings.Replace(raw, "auto_merge = true", "auto_merge = false", 1)
				case "checks empty":
					return strings.Replace(raw, "required_github_checks = ['quality']", "required_github_checks = []", 1)
				case "checks unset":
					return strings.Replace(raw, "required_github_checks = ['quality']", "", 1)
				}
				return raw
			})
			approveMergeFixture(t, f, task, tc.lane)
			if tc.name != "judge missing" {
				verdict := "MERGE"
				if tc.name == "judge hold" {
					verdict = "HOLD"
				}
				in := judgeInput(verdict)
				delete(in, "lane_raise")
				lifecycleResult(t, recordReviewTask(t, f, in, "judge", "agent:sol-judge", task), "review.record")
			}
			switch tc.name {
			case "lane raised":
				lifecycleResult(t, f.run("--json", "issue", "update", task, "--lane", "standard", "--actor", "human:mark", "--idempotency-key", "raise-lane"), "issue.update")
			case "merge hold":
				lifecycleResult(t, f.run("--json", "hold", task, "--actor", "human:mark", "--reason", "Wait", "--idempotency-key", "hold"), "task.hold")
			case "base behind":
				writeBackupTestFile(t, filepath.Join(f.workspace, "unrelated.md"), "new default\n")
				runGitForTest(t, f.workspace, "add", "unrelated.md")
				runGitForTest(t, f.workspace, "commit", "-m", "Advance known default")
				runGitForTest(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
			case "fingerprint unavailable":
				head := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD"))
				removeReportCommit(t, f, head)
			}
			before := startEventCount(t, f.workspace)
			shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			readiness, ok := shown["merge_readiness"].(map[string]any)
			if !ok {
				t.Fatalf("missing merge_readiness: %v", shown)
			}
			if readiness["ready"] != (tc.missing == "") || readiness["head"] != shown["handoff"].(map[string]any)["head"] {
				t.Fatalf("readiness=%v", readiness)
			}
			missing := fmt.Sprint(readiness["missing"])
			wantMissing := "[]"
			if tc.missing != "" {
				wantMissing = "[" + tc.missing + "]"
			}
			if missing != wantMissing {
				t.Fatalf("missing=%s, want %s", missing, tc.missing)
			}
			if tc.name != "checks unset" && tc.name != "checks empty" && fmt.Sprint(readiness["required_github_checks"]) != "[quality]" {
				t.Fatalf("lost GitHub checks: %v", readiness)
			}
			text := f.run("show", task)
			if text.err != nil || !strings.Contains(text.stdout, "Auto-merge") || tc.missing != "" && !strings.Contains(text.stdout, tc.missing) {
				t.Fatalf("text readiness=%+v", text)
			}
			if startEventCount(t, f.workspace) != before {
				t.Fatal("readiness read wrote ledger events")
			}
		})
	}
}

func TestShowMergeReadinessRequiresApprovalAfterClosedChanges(t *testing.T) {
	t.Parallel()
	f, task := mergePolicyFixture(t, "standard")
	approveMergeFixture(t, f, task, "standard")
	changed, _ := lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "changes", "human:courier", task), "review.record")
	finding := changed["round"].(map[string]any)["findings"].([]any)[0].(map[string]any)["id"].(string)
	prepareSecondReviewHandoff(t, f, task)
	reviewHandoffTask(t, f, "unchanged-handoff", task)
	lifecycleResult(t, f.run("--json", "finding", "close", finding, "--actor", "human:mark", "--reason", "Accept this finding manually", "--idempotency-key", "close"), "finding.close")
	in := judgeInput("MERGE")
	delete(in, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, f, in, "judge", "agent:sol-judge", task), "review.record")
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	ready, ok := shown["merge_readiness"].(map[string]any)
	if !ok || ready["ready"] != false || fmt.Sprint(ready["missing"]) != "[reviews-not-approved]" {
		t.Fatalf("closed CHANGES permitted automatic merge: %v", ready)
	}
	lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "approved-again", "human:courier", task), "review.record")
	shown, _ = lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	if ready := shown["merge_readiness"].(map[string]any); ready["ready"] != true {
		t.Fatalf("new approval did not restore readiness: %v", ready)
	}
}
