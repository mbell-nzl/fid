package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestAssuredDefaultBehindSealedReadiness(t *testing.T) {
	t.Parallel()
	for _, verdict := range []string{"MERGE", "HOLD"} {
		t.Run(verdict, func(t *testing.T) {
			t.Parallel()
			f, task := mergePolicyFixture(t, "assured")
			stubOpenUpdatePR(t, f, task)
			approveMergeFixture(t, f, task, "assured")
			in := judgeInput(verdict)
			delete(in, "lane_raise")
			r, _ := lifecycleResult(t, recordReviewTask(t, f, in, "judge", "agent:sol-judge", task), "review.record")
			judge := r["round"].(map[string]any)["id"]
			for update := range 2 {
				shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
				readiness := shown["merge_readiness"].(map[string]any)
				if readiness["ready"] != false || fmt.Sprint(readiness["missing"]) != "[assured-lane]" {
					t.Errorf("sealed readiness at update %d: %v", update, readiness)
				}
				text := f.run("show", task)
				if text.err != nil || !strings.Contains(text.stdout, "missing: assured-lane") || strings.Contains(text.stdout, "judge-not-merge") {
					t.Errorf("sealed readiness in text at update %d: %s", update, text.stdout)
				}
				round := shown["judge_rounds"].([]any)[0].(map[string]any)
				if round["id"] != judge || round["current"] != true || round["sealed"] != true || round["verdict"] != "" {
					t.Fatalf("sealed judge at update %d: %v", update, round)
				}
				if update == 0 {
					behindJudgeUpdate(t, f, task, 0, false)
				}
			}
			approveSuccess(t, approveForTest(f, task, task+"\n", true))
			shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			round := shown["judge_rounds"].([]any)[0].(map[string]any)
			call, ok := round["person_call"].(map[string]any)
			if !ok || round["id"] != judge || round["current"] != true || round["sealed"] == true || round["verdict"] != verdict || round["reason"] != in["reason"] || round["agrees"] != (verdict == "MERGE") || call["verdict"] != "MERGE" || call["handoff_id"] != shown["handoff"].(map[string]any)["id"] {
				t.Fatalf("person's call failed to reveal the inherited judge: %v", round)
			}
			text := f.run("show", task)
			if text.err != nil || !strings.Contains(text.stdout, "Judge "+verdict+":") {
				t.Fatalf("person's call failed to reveal the inherited judge in text: %s", text.stdout)
			}
			want := "[assured-lane]"
			if verdict == "HOLD" {
				want = "[assured-lane judge-not-merge]"
			}
			readiness := shown["merge_readiness"].(map[string]any)
			if readiness["ready"] != false || fmt.Sprint(readiness["missing"]) != want {
				t.Fatalf("revealed readiness: %v, want %s", readiness, want)
			}
		})
	}
}

func TestRaisedAssuredLaneSealsReadiness(t *testing.T) {
	t.Parallel()
	for _, verdict := range []string{"MERGE", "HOLD"} {
		t.Run(verdict, func(t *testing.T) {
			t.Parallel()
			f, task := mergePolicyFixture(t, "standard")
			approveMergeFixture(t, f, task, "standard")
			in := judgeInput(verdict)
			delete(in, "lane_raise")
			lifecycleResult(t, recordReviewTask(t, f, in, "judge", "agent:sol-judge", task), "review.record")
			lifecycleResult(t, f.run("--json", "issue", "update", task, "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "raise-lane"), "issue.update")
			shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			round := shown["judge_rounds"].([]any)[0].(map[string]any)
			if round["sealed"] != true || round["verdict"] != "" {
				t.Fatalf("raised task revealed the judge: %v", round)
			}
			readiness := shown["merge_readiness"].(map[string]any)
			if readiness["ready"] != false || fmt.Sprint(readiness["missing"]) != "[assured-lane lane-changed]" {
				t.Fatalf("raised task readiness reveals the judge: %v", readiness)
			}
			text := f.run("show", task)
			if text.err != nil || !strings.Contains(text.stdout, "missing: assured-lane, lane-changed") || strings.Contains(text.stdout, "judge-not-merge") {
				t.Fatalf("raised task text readiness: %s", text.stdout)
			}
		})
	}
}
