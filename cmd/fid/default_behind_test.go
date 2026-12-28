package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestDefaultBehindSelection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, lane string
		want       bool
	}{
		{"standard", "standard", true},
		{"routine", "routine", true},
		{"disabled", "standard", false},
		{"assured", "assured", true},
		{"assured judge hold", "assured", true},
		{"assured judge missing", "assured", false},
		{"assured checks missing", "assured", true},
		{"assured review due", "assured", false},
		{"assured separate due", "assured", false},
		{"assured merge held", "assured", false},
		{"assured already current", "assured", false},
		{"assured recorded merge", "assured", false},
		{"lane raised", "standard", false},
		{"review due", "standard", false},
		{"judge missing", "standard", false},
		{"judge hold", "standard", false},
		{"merge held", "standard", false},
		{"checks missing", "standard", false},
		{"already current", "standard", false},
		{"recorded merge", "standard", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, task := mergePolicyFixture(t, tc.lane, func(raw string) string {
				raw = strings.ReplaceAll(raw, "[lanes."+tc.lane+"]", "[lanes."+tc.lane+"]\nrework_cap=0")
				if tc.name == "disabled" {
					raw = strings.ReplaceAll(raw, "auto_merge = true", "auto_merge = false")
				}
				if strings.HasSuffix(tc.name, "checks missing") {
					raw = strings.ReplaceAll(raw, "required_github_checks = ['quality']", "required_github_checks = []")
				}
				return raw
			})
			if tc.lane == "assured" {
				stubOpenUpdatePR(t, f, task)
			}
			if tc.name == "assured separate due" {
				approveMergeFixture(t, f, task, "standard")
			} else if !strings.HasSuffix(tc.name, "review due") {
				approveMergeFixture(t, f, task, tc.lane)
				if !strings.HasSuffix(tc.name, "judge missing") {
					verdict := "MERGE"
					if strings.HasSuffix(tc.name, "judge hold") {
						verdict = "HOLD"
					}
					in := judgeInput(verdict)
					delete(in, "lane_raise")
					lifecycleResult(t, recordReviewTask(t, f, in, "judge", "agent:sol-judge", task), "review.record")
				}
			}
			if strings.HasSuffix(tc.name, "merge held") {
				lifecycleResult(t, f.run("--json", "hold", task, "--actor", "human:mark", "--reason", "Wait", "--idempotency-key", "hold"), "task.hold")
			}
			if strings.HasSuffix(tc.name, "recorded merge") {
				startSQL(t, f, fmt.Sprintf(`INSERT INTO merge_observations(id,task_id,handoff_id,merge_commit,record_json) SELECT 'MRG-abcdef',task_id,id,'%s','{}' FROM handoffs WHERE task_id='%s'`, strings.Repeat("a", 40), task))
			}
			if tc.name == "lane raised" {
				lifecycleResult(t, f.run("--json", "issue", "update", task, "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "raise-lane"), "issue.update")
			}
			commit := ""
			if !strings.HasSuffix(tc.name, "already current") {
				commit = moveConflictDefault(t, f, false)
			}
			before := startEventCount(t, f.workspace)
			peek, _ := lifecycleResult(t, f.run("--json", "next"), "next.get")
			if tc.name == "lane raised" {
				if peek["kind"] != "none" {
					t.Errorf("raised lane peek=%v, want none", peek)
				}
				claimed, event := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
				if claimed["kind"] != "none" || event != nil {
					t.Errorf("raised lane claim=%v, event=%v, want none and no event", claimed, event)
				}
				shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
				if shown["issue"].(map[string]any)["status"] != "in_review" {
					t.Errorf("raised lane task=%v, want in_review", shown["issue"])
				}
				if after := startEventCount(t, f.workspace); after != before {
					t.Errorf("raised lane selection appended %d events, want zero", after-before)
				}
				return
			}
			if (peek["kind"] == "rework") != tc.want {
				t.Fatalf("next=%v, want update=%t", peek, tc.want)
			}
			if startEventCount(t, f.workspace) != before {
				t.Fatal("peek wrote to the ledger")
			}
			if !tc.want {
				return
			}
			evidence := peek["rework"].(map[string]any)
			if evidence["cause"] != "default-behind" || evidence["default_commit"] != commit || evidence["default_ref"] != "origin/trunk" || fmt.Sprint(evidence["conflicting_paths"]) != "[]" {
				t.Fatalf("update evidence=%v", evidence)
			}
			text := f.run("next", "--explain")
			if text.err != nil || !strings.Contains(text.stdout, "default-behind") || !strings.Contains(text.stdout, "origin/trunk") {
				t.Fatalf("update explanation=%+v", text)
			}
			status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
			if !strings.Contains(fmt.Sprint(status["needs_you"]), "default-behind") || !strings.Contains(fmt.Sprint(status["needs_you"]), "PR base is behind origin/trunk") {
				t.Fatalf("status did not describe builder update: %v", status)
			}
			if tc.lane != "assured" {
				if !strings.Contains(fmt.Sprint(status["needs_you"]), "next_action:fid next --claim in the builder's worktree") {
					t.Errorf("delegated update JSON guidance changed: %v", status["needs_you"])
				}
				statusText := f.run("status")
				if statusText.err != nil || !strings.Contains(statusText.stdout, "fid next --claim --actor <actor> --model <family>/<model>") {
					t.Errorf("delegated update text guidance changed: %+v", statusText)
				}
			}
			original := f.workspace
			f.workspace = gittest.AddWorktree(t, original)
			other, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:other", "--model", "codex/gpt-6.1-sol"), "next.claim")
			if other["kind"] != "none" {
				t.Fatalf("other worktree got update: %v", other)
			}
			f.workspace = original
			claimed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
			if claimed["kind"] != "rework" || claimed["hold"].(map[string]any)["replaces"] == nil || claimed["task"].(map[string]any)["status"] != "in_progress" {
				t.Fatalf("update claim=%v", claimed)
			}
			again, event := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
			if again["kind"] != "resume" || event != nil {
				t.Fatalf("update charged rework cap: %v", again)
			}
		})
	}
}
