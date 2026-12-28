package main

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestAssuredDefaultBehindEditedEvidence(t *testing.T) {
	t.Parallel()
	f, task, judge := behindJudgeFixtureForLane(t, "assured")
	approveSuccess(t, approveForTest(f, task, task+"\n", true))
	before, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	originalCall := before["handoff"].(map[string]any)["id"].(string)
	behindJudgeUpdate(t, f, task, 0, true)
	if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	if shown["approval"].(map[string]any)["state"] != "stale" || shown["merge_readiness"].(map[string]any)["ready"] != false {
		t.Fatalf("edited update retained approval or allowed automatic merging: %v", shown)
	}
	listed, _ := lifecycleResult(t, f.run("--json", "review", "list", task), "review.list")
	rounds := listed["rounds"].([]any)
	if len(rounds) != 3 {
		t.Fatalf("edit added or lost review rounds: %v", rounds)
	}
	for _, raw := range rounds {
		round := raw.(map[string]any)
		if round["current"] != false {
			t.Fatalf("edited update retained round currency: %v", round)
		}
	}
	// The earlier person's call still reveals the stale judge. A new judge
	// is due after both new reviews, just as for the original hand-off.
	assertEditedJudge(t, f, task, judge, false, originalCall)
	f.workspace = gittest.AddWorktree(t, f.workspace)
	for _, stream := range []string{"primary", "separate"} {
		peek, _ := lifecycleResult(t, f.run("--json", "next", "--actor", "agent:reviewer"), "next.get")
		if peek["kind"] != "review" || peek["review"].(map[string]any)["stream"] != stream {
			t.Fatalf("expected new %s review: %v", stream, peek)
		}
		in := reviewInput()
		in["stream"] = stream
		in["reviewer"].(map[string]any)["session_id"] = "updated-" + stream
		lifecycleResult(t, recordReviewTask(t, f, in, "updated-"+stream, "human:courier", task), "review.record")
	}
	peek, _ := lifecycleResult(t, f.run("--json", "next", "--actor", "agent:other-judge"), "next.get")
	if peek["kind"] != "judge" {
		t.Fatalf("edited update did not require a new judge: %v", peek)
	}
}

func TestDefaultBehindEditedJudgeStaysSealed(t *testing.T) {
	t.Parallel()
	for _, trigger := range []string{"approve", "hold", "merge"} {
		for _, updates := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/updates=%d", trigger, updates), func(t *testing.T) {
				t.Parallel()
				f, task, judge := behindJudgeFixture(t)
				if updates == 2 {
					behindJudgeUpdate(t, f, task, 0, false)
				}
				behindJudgeUpdate(t, f, task, updates, true)
				assertEditedJudge(t, f, task, judge, true, "")
				switch trigger {
				case "approve":
					approveSuccess(t, approveForTest(f, task, task+"\n", true))
				case "hold":
					lifecycleResult(t, f.run("--json", "hold", task, "--actor", "human:mark", "--reason", "Call on edited update"), "task.hold")
				case "merge":
					recordBehindMerge(t, f, task)
				}
				for _, phase := range []string{"live", "rebuilt", "imported"} {
					t.Run(phase, func(t *testing.T) {
						if phase == "rebuilt" {
							if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
								t.Fatal(err)
							}
						}
						if phase == "imported" {
							importEditedJudge(t, f, judge, true)
						}
						assertEditedJudge(t, f, task, judge, true, "")
						postBehindJudge(t, f.workspace, judge, true)
					})
				}
			})
		}
	}
}

func TestDefaultBehindJudgeComparisonSurvivesEdit(t *testing.T) {
	t.Parallel()
	for _, cleanUpdate := range []bool{false, true} {
		t.Run(fmt.Sprintf("call-after-clean-update=%t", cleanUpdate), func(t *testing.T) {
			t.Parallel()
			f, task, judge := behindJudgeFixture(t)
			if cleanUpdate {
				behindJudgeUpdate(t, f, task, 0, false)
			}
			approveSuccess(t, approveForTest(f, task, task+"\n", true))
			shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			originalCall := shown["handoff"].(map[string]any)["id"].(string)
			behindJudgeUpdate(t, f, task, 1, true)
			lifecycleResult(t, f.run("--json", "hold", task, "--actor", "human:mark", "--reason", "Different call on edited work"), "task.hold")
			for _, phase := range []string{"live", "rebuilt", "imported"} {
				if phase == "rebuilt" {
					if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
						t.Fatal(err)
					}
				}
				if phase == "imported" {
					importEditedJudge(t, f, judge, false)
				}
				assertEditedJudge(t, f, task, judge, false, originalCall)
			}
		})
	}
}

func assertEditedJudge(t *testing.T, f *statusFixture, task, judge string, sealed bool, originalCall string) {
	t.Helper()
	assertBehindDelivery(t, f.workspace, judge, sealed)
	assertBehindApproval(t, f, task, sealed)
	for _, surface := range []struct {
		args             []string
		operation, field string
	}{
		{[]string{"--json", "show", task}, "issue.show", "judge_rounds"},
		{[]string{"--json", "review", "list", task}, "review.list", "rounds"},
	} {
		fields, _ := lifecycleResult(t, f.run(surface.args...), surface.operation)
		found := false
		for _, raw := range fields[surface.field].([]any) {
			r := raw.(map[string]any)
			if r["id"] != judge {
				continue
			}
			found = true
			if r["current"] != false || (r["sealed"] == true) != sealed {
				t.Errorf("%s: edited update judge currency or sealing: %v", surface.operation, r)
			}
			if sealed {
				if r["person_call"] != nil || r["agrees"] != nil || r["verdict"] != "" || r["reason"] != nil {
					t.Errorf("%s: edited hand-off revealed stale judge: %v", surface.operation, r)
				}
			} else {
				call, ok := r["person_call"].(map[string]any)
				if !ok || call["handoff_id"] != originalCall || call["verdict"] != "MERGE" || r["agrees"] != true {
					t.Errorf("%s: edited update replaced earlier valid comparison: %v", surface.operation, r)
				}
			}
		}
		if !found {
			t.Fatalf("%s omitted stale judge %s", surface.operation, judge)
		}
	}
}

func importEditedJudge(t *testing.T, f *statusFixture, judge string, sealed bool) {
	t.Helper()
	archive := filepath.Join(t.TempDir(), "edited-judge.zip")
	lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
	target := gittest.NewWorkspace(t)
	lifecycleResult(t, executeCommandForTest(target, "--json", "export", "import", archive, "--repository", target, "--idempotency-key", "edited-judge-import"), "export.import")
	// Canonical rendering and actual delivery need no comparison objects.
	assertBehindDelivery(t, target, judge, sealed)
	if sealed {
		postBehindJudge(t, target, judge, true)
	}
	runGitForTest(t, target, "fetch", f.workspace, "HEAD", "refs/remotes/origin/trunk:refs/remotes/origin/trunk")
	f.workspace = target
}
