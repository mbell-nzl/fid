//go:build fid_epic_rehearsal

package main

import (
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/reviewcomment"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalJudgeVisibleImmediately(t *testing.T) {
	t.Parallel()
	for _, verdict := range []string{"MERGE", "HOLD"} {
		t.Run(verdict, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, false)
			input := judgeInput(verdict)
			delete(input, "lane_raise")
			recorded, _ := lifecycleResult(t, recordReviewTask(t, m.f, input, "judge", "agent:sol-judge", m.task), "review.record")
			round := recorded["round"].(map[string]any)
			if round["verdict"] != verdict || round["sealed"] == true || round["person_call"] != nil || round["agrees"] != nil {
				t.Fatalf("run judge receipt must show its own call immediately: %v", round)
			}
			id := round["id"].(string)
			for _, rebuild := range []bool{false, true} {
				if rebuild {
					lifecycleResult(t, m.f.run("--json", "epic", "withdraw", m.epic, "--actor", "human:mark", "--reason", "Pause after judge"), "epic.withdraw")
					if got := m.f.run("rebuild"); got.err != nil {
						t.Fatalf("rebuild: %+v", got)
					}
				}
				for _, args := range [][]string{{"review", "list", m.task}, {"show", m.task}, {"status"}} {
					for _, jsonMode := range []bool{false, true} {
						call := append([]string{}, args...)
						if jsonMode {
							call = append([]string{"--json"}, call...)
						}
						got := m.f.run(call...)
						if got.err != nil || !strings.Contains(got.stdout, verdict) || !strings.Contains(strings.Join(strings.Fields(got.stdout), " "), "evidence supports this call") || strings.Contains(got.stdout, "recorded and sealed") || strings.Contains(got.stdout, "person_call") {
							t.Fatalf("run judge visibility %v: %+v", call, got)
						}
					}
				}
				q, err := reviewwork.OpenProjection(m.f.workspace)
				if err != nil {
					t.Fatal(err)
				}
				subject, err := reviewcomment.ReadSubject(q, id)
				_ = q.Close()
				if err != nil || !strings.Contains(subject.Body, verdict) || !strings.Contains(subject.Body, "evidence supports this call") || strings.Contains(subject.Body, "Person's first call") {
					t.Fatalf("run judge comment: %+v, %v", subject, err)
				}
			}
		})
	}
}

func TestPreApprovalRehearsalLoopRequiresBothAssuredReviews(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"ordinary switch off", "waived check lane"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, false, false, func(raw string) string {
				if mode == "ordinary switch off" {
					return strings.Replace(raw, "[lanes.assured]", "[lanes.assured]\nseparate_review = false", 1)
				}
				return raw
			})
			if mode == "waived check lane" {
				waiveSuccess(t, waiveForTest(m.f, m.task, m.task+"\n", true, "--lane", "standard", "--idempotency-key", "waiver"))
			}
			// Use a different worktree, as the loop does for every review.
			root := gittest.AddWorktree(t, m.f.workspace)
			got, _ := lifecycleResult(t, executeCommandForTest(root, "--json", "next", "--epic", m.epic, "--actor", "agent:other-reviewer"), "next.get")
			if got["kind"] != "review" || got["review"].(map[string]any)["stream"] != "separate" {
				t.Fatalf("epic Assured task must get a separate review under %s: %v", mode, got)
			}
		})
	}
}
