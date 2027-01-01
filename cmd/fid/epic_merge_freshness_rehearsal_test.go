//go:build fid_epic_rehearsal

package main

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/mergework"
)

func TestPreApprovalRehearsalEpicMergeDuringFinalObservation(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"withdrawal", "PR changed"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "routine", "notes.md", false, false, true)
			permit := m.permit(t)
			runner := m.runner(t)
			changed := false
			err := mergework.RecheckEpicMerge(context.Background(), m.options, permit, func(ctx context.Context, args, env []string) github.Result {
				// After the recheck's local read and its first PR read, change
				// permission while the CI artifact itself is being observed.
				if len(args) > 5 && strings.HasSuffix(args[5], practiceZip) {
					changed = true
					if change == "withdrawal" {
						lifecycleResult(t, m.f.run("--json", "epic", "withdraw", m.epic, "--actor", "human:mark", "--reason", "Stop during CI read"), "epic.withdraw")
					} else {
						m.remote["pr"].(map[string]any)["headRefOid"] = m.request.Base
					}
				}
				return runner(ctx, args, env)
			}, func(mergework.EpicMergePermit) error {
				t.Fatal("dispatched after permission changed during final read")
				return nil
			})
			if !changed {
				t.Fatal("final recheck did not read CI tree artifact")
			}
			assertEpicMergeRefusal(t, err, "withdrawn", "pull request changed")
		})
	}
}

func TestPreApprovalRehearsalEpicMergeOtherTaskRetargetedDuringCI(t *testing.T) {
	t.Parallel()
	first, task := epicMergePair(t)
	second := secondEpicMergeFixture(t, first, task, first.request.Base, true)
	permit := second.permit(t)
	ctx := context.Background()
	before := startEventCount(t, second.f.workspace)
	runner := second.runner(t)
	moved := false
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, second.options, permit, func(ctx context.Context, args, env []string) github.Result {
		if len(args) > 5 && strings.HasSuffix(args[5], practiceZip) {
			// The other task's PR is retargeted after the first PR
			// observation, while final CI evidence is being read.
			first.remote["pr"].(map[string]any)["baseRefName"] = "trunk"
			moved = true
		}
		return runner(ctx, args, env)
	})
	if !moved {
		t.Fatal("final recheck did not read CI tree artifact")
	}
	if err == nil || !strings.Contains(err.Error(), first.task) || !strings.Contains(err.Error(), first.request.PR) || !strings.Contains(err.Error(), "base-branch mismatch") || !strings.Contains(err.Error(), "got trunk") {
		t.Errorf("retargeted PR %s for task %s escaped detection during CI: %v", first.request.PR, first.task, err)
	}
	if attempt.ID != "" || startEventCount(t, second.f.workspace) != before {
		t.Fatalf("retargeting during CI allowed attempt %s to be written", attempt.ID)
	}
}

func TestPreApprovalRehearsalEpicMergeCheckedHeadRecordedDuringCI(t *testing.T) {
	t.Parallel()
	first, task := epicMergePair(t)
	f := *first.f
	f.workspace = gittest.AddWorktree(t, first.f.workspace)
	identityGit(t, f.workspace, "checkout", "--detach", first.request.Base)
	// A person can take over another task while the first is in review.
	taken, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--model", "codex/gpt-6.1-sol", "--reason", "Prepare task for history freshness rehearsal"), "task.takeover")
	hold := taken["hold_id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "second-start"), "task.start")
	head := reportCommit(t, &f, "second.go")
	replayed := practiceHistoryCommit(t, first, head+"^{tree}", "Squash unchecked task onto main", first.request.Base)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", replayed)
	first.greenDefault(t, replayed)

	// The second head is not recorded yet, so the available evidence still
	// permits the first task. The new check changes only the history snapshot.
	permit := first.permit(t)
	runner := first.runner(t)
	afterCheck := 0
	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, first.options, permit, func(ctx context.Context, args, env []string) github.Result {
		if afterCheck == 0 && len(args) > 5 && strings.HasSuffix(args[5], practiceZip) {
			lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "human:mark", "--idempotency-key", "second-check"), "check.execute")
			afterCheck = startEventCount(t, f.workspace)
		}
		return runner(ctx, args, env)
	})
	if afterCheck == 0 {
		t.Fatal("final recheck did not observe CI artifact")
	}
	if err == nil || !strings.Contains(err.Error(), "epic merge evidence changed during GitHub observation") {
		t.Errorf("new checked head %s did not invalidate the history snapshot: %v", head, err)
	}
	if attempt.ID != "" || startEventCount(t, f.workspace) != afterCheck {
		t.Fatalf("newly recorded checked head allowed attempt %s to be written", attempt.ID)
	}
	err = mergework.VerifyEpicRunBranches(ctx, first.options, first.epic, first.request.Target.RunID, first.runner(t))
	if err == nil || !strings.Contains(err.Error(), task) || !strings.Contains(err.Error(), replayed) {
		t.Fatalf("fresh history did not identify task %s replayed as %s: %v", task, replayed, err)
	}
}

func TestPreApprovalRehearsalEpicMergeCurrentReviewsAndChecks(t *testing.T) {
	t.Parallel()
	t.Run("new review profile", func(t *testing.T) {
		t.Parallel()
		m := newEpicPermitFixture(t, "standard", "work.go", false, false, false, func(raw string) string {
			return strings.Replace(raw, "test_adequacy = ['**/*.go']", "test_adequacy = []", 1)
		})
		in := reviewInput()
		in["profiles"] = []string{"code"}
		lifecycleResult(t, recordReviewTask(t, m.f, in, "primary", "agent:reviewer", m.task), "review.record")
		m.recordJudge(t, "MERGE")
		permit := m.permit(t)
		sha := m.changeDefaultPolicy(t, func(raw string) string {
			return strings.Replace(raw, "test_adequacy = []", "test_adequacy = ['**/*.go']", 1)
		})
		m.greenDefault(t, sha)
		m.refuseRecheck(t, permit, "primary review")
	})
	t.Run("kept check evidence", func(t *testing.T) {
		t.Parallel()
		m := newEpicPermitFixture(t, "assured", "work.go", true, true, true, func(raw string) string { return raw + "\nartifacts = ['work.go']\n" })
		permit := m.permit(t)
		if err := os.Remove(keptTaskCheckPath(t, m.f, m.task)); err != nil {
			t.Fatal(err)
		}
		m.refuseRecheck(t, permit, "check artifacts unavailable")
	})
	t.Run("judge hold", func(t *testing.T) {
		t.Parallel()
		m := newEpicPermitFixture(t, "assured", "work.go", true, true, false)
		m.recordJudge(t, "HOLD")
		m.refuseInitial(t, "in-review task")
	})
	t.Run("waiver cannot replace code review", func(t *testing.T) {
		t.Parallel()
		m := newEpicPermitFixture(t, "assured", "work.go", false, false, false)
		waiveSuccess(t, waiveForTest(m.f, m.task, m.task+"\n", true, "--lane", "routine", "--idempotency-key", "waiver"))
		in := reviewInput()
		in["profiles"] = []string{"test-adequacy"}
		lifecycleResult(t, recordReviewTask(t, m.f, in, "primary", "agent:reviewer", m.task), "review.record")
		m.recordJudge(t, "MERGE")
		m.refuseInitial(t, "primary review")
	})
	t.Run("waiver cannot replace rollback", func(t *testing.T) {
		t.Parallel()
		m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
		waiveSuccess(t, waiveForTest(m.f, m.task, m.task+"\n", true, "--lane", "standard", "--idempotency-key", "waiver"))
		permit := m.permit(t)
		m.remote["pr"].(map[string]any)["body"] = "Reviewed change"
		m.refuseRecheck(t, permit, "Rollback")
	})
}

func (m *epicPermitFixture) recordJudge(t *testing.T, verdict string) {
	t.Helper()
	in := judgeInput(verdict)
	delete(in, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, m.f, in, "judge", "agent:sol-judge", m.task), "review.record")
}

func TestPreApprovalRehearsalEpicMergeLateSeparateReview(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, actor, session string
		independent          bool
	}{
		{"judge actor", "agent:sol-judge", "separate-session", false},
		{"judge session", "agent:reviewer", "judge-session", false},
		{"independent", "agent:other-reviewer", "separate-session", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Ordinary policy permits the judge to record its call before the
			// second review. The epic still requires both independent roles.
			m := newEpicPermitFixture(t, "assured", "work.go", true, false, true, func(raw string) string {
				return strings.Replace(raw, "[lanes.assured]", "[lanes.assured]\nseparate_review = false", 1)
			})
			in := reviewInput()
			in["stream"] = "separate"
			in["reviewer"].(map[string]any)["actor"] = tc.actor
			in["reviewer"].(map[string]any)["session_id"] = tc.session
			lifecycleResult(t, recordReviewTask(t, m.f, in, "late-separate", tc.actor, m.task), "review.record")
			if !tc.independent {
				m.refuseInitial(t, "judge must be independent")
				return
			}
			permit := m.permit(t)
			sent := 0
			err := mergework.RecheckEpicMerge(context.Background(), m.options, permit, m.runner(t), func(mergework.EpicMergePermit) error {
				sent++
				return nil
			})
			if err != nil || sent != 1 {
				t.Fatalf("independent late review refused: %d attempts, %v", sent, err)
			}
		})
	}
}

func TestPreApprovalRehearsalEpicMergeReplacedHandOff(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	permit := m.rehandOffWithClosedMajor(t)
	primary := reviewInput()
	primary["reviewer"].(map[string]any)["session_id"] = "review-session-2"
	lifecycleResult(t, recordReviewTask(t, m.f, primary, "fresh-primary", "agent:reviewer", m.task), "review.record")
	// The separate review still approves the unchanged fingerprint, but the
	// earlier judge call cannot authorize a new hand-off.
	m.refuseInitial(t, "judge's MERGE")
	in := judgeInput("MERGE")
	delete(in, "lane_raise")
	in["reviewer"].(map[string]any)["session_id"] = "judge-session-2"
	lifecycleResult(t, recordReviewTask(t, m.f, in, "fresh-judge", "agent:sol-judge", m.task), "review.record")
	fresh := m.permit(t)
	if fresh.Request.HandoffID == permit.Request.HandoffID || fresh.ReviewIDs[0] == permit.ReviewIDs[0] || fresh.ReviewIDs[1] != permit.ReviewIDs[1] || fresh.ReviewIDs[2] == permit.ReviewIDs[2] {
		t.Fatalf("wrong currency after re-hand-off: old %+v, fresh %+v", permit, fresh)
	}
}

func TestPreApprovalRehearsalEpicMergeClosedMajorNeedsApproval(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	m.rehandOffWithClosedMajor(t)
	in := judgeInput("MERGE")
	delete(in, "lane_raise")
	in["reviewer"].(map[string]any)["session_id"] = "judge-session-2"
	lifecycleResult(t, recordReviewTask(t, m.f, in, "fresh-judge", "agent:sol-judge", m.task), "review.record")
	// Closing the finding does not replace the latest primary CHANGES verdict.
	m.refuseInitial(t, "primary review")
}

func (m *epicPermitFixture) rehandOffWithClosedMajor(t *testing.T) mergework.EpicMergePermit {
	t.Helper()
	permit := m.permit(t)
	changed, _ := lifecycleResult(t, recordReviewTask(t, m.f, changesInput("primary"), "changes", "agent:reviewer", m.task), "review.record")
	finding := changed["round"].(map[string]any)["findings"].([]any)[0].(map[string]any)["id"].(string)
	claimed, _ := lifecycleResult(t, m.f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol", "--epic", m.epic), "next.claim")
	if claimed["kind"] != "rework" {
		t.Fatalf("expected rework: %v", claimed)
	}
	hold := claimed["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, m.f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "recheck"), "check.execute")
	handoff, _ := lifecycleResult(t, runEpicTargetHandoff(t, m.f, doneRunner(t, m.facts, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "rehand", "--pr", m.request.PR), "task.handoff")
	m.refuseRecheck(t, permit, "latest hand-off")
	m.request.HandoffID = handoff["handoff_id"].(string)
	// Keeping the exact tree cannot close a reviewer's major finding.
	m.refuseInitial(t, "open major")
	lifecycleResult(t, m.f.run("--json", "finding", "close", finding, "--actor", "human:mark", "--reason", "Reviewed additional evidence", "--idempotency-key", "close"), "finding.close")
	return permit
}

func TestPreApprovalRehearsalEpicMergeApprovalAndDefaultBinding(t *testing.T) {
	t.Parallel()
	t.Run("reapproval", func(t *testing.T) {
		t.Parallel()
		m := newEpicPermitFixture(t, "routine", "notes.md", false, false, true)
		old := m.permit(t)
		addPlanCriterion(t, m.f, m.task, "Additional criterion confirmed for existing work", 1)
		approved := runPreApproval(m.f, preApprovalRunner(t, m.f, "success"), "human:mark", m.epic, "yes current\n"+m.epic+"\n", true, true)
		if approved.err != nil || approved.stdout == "" {
			t.Fatalf("reapproval: %#v", approved)
		}
		m.refuseRecheck(t, old, "permission changed")
		if newPermit := m.permit(t); newPermit.ApprovalID == old.ApprovalID || newPermit.Request != old.Request {
			t.Fatalf("reapproval binding: %+v", newPermit)
		}
	})
	t.Run("new default tip", func(t *testing.T) {
		t.Parallel()
		m := newEpicPermitFixture(t, "routine", "notes.md", false, false, true)
		old := m.permit(t)
		sha := m.changeDefaultPolicy(t, func(raw string) string { return raw })
		m.greenDefault(t, sha)
		m.refuseRecheck(t, old, "permission changed")
		if newPermit := m.permit(t); newPermit.Default.Commit != sha || newPermit.Request != old.Request {
			t.Fatalf("new default binding: %+v", newPermit)
		}
	})
	t.Run("new required GitHub check", func(t *testing.T) {
		t.Parallel()
		m := newEpicPermitFixture(t, "routine", "notes.md", false, false, true)
		old := m.permit(t)
		sha := m.changeDefaultPolicy(t, func(raw string) string {
			return strings.Replace(raw, "required_github_checks = ['quality']", "required_github_checks = ['quality', 'external']", 1)
		})
		m.greenDefault(t, sha)
		m.refuseRecheck(t, old, "missing successful GitHub check external")
		m.remote["commits/"+m.request.Head+"/status?per_page=100"] = []any{map[string]any{"sha": m.request.Head, "total_count": 1, "statuses": []map[string]any{{"context": "external", "state": "success"}}}}
		if p := m.permit(t); len(p.RequiredGitHubChecks) != 2 {
			t.Fatalf("updated GitHub check list: %+v", p)
		}
	})
}

func (m *epicPermitFixture) greenDefault(t *testing.T, sha string) {
	t.Helper()
	m.remote["git/ref/heads/trunk"] = practiceBranchRef("trunk", sha)
	m.remote["actions/runs?head_sha="+sha+"&per_page=100&page=1&branch=trunk&event=push"] = map[string]any{"total_count": 1, "runs": []github.WorkflowRun{{ID: 2, Attempt: 1, WorkflowID: 8, Name: "ci", Path: ".github/workflows/ci.yml", Event: "push", HeadSHA: sha, HeadBranch: "trunk", Status: "completed", Conclusion: "success", URL: "https://github.com/example/practice/actions/runs/2"}}}
}

func TestPreApprovalRehearsalEpicMergeReadyAfterSkippedDraft(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "routine", "notes.md", false, false, true)
	checks := append(m.headChecks(), map[string]any{"id": 99, "name": "quality", "head_sha": m.request.Head, "status": "completed", "conclusion": "skipped", "completed_at": "2026-12-25T09:00:00Z", "app": map[string]any{"id": 15368}})
	m.remote[m.checkPath()] = practiceCollection("check_runs", checks)
	permit := m.permit(t)
	if permit.CI.RunID != 23 || len(permit.CI.CheckIDs) != 6 {
		t.Fatalf("draft run displaced successful CI: %+v", permit.CI)
	}
}

func TestPreApprovalRehearsalEpicMergeTakeoverStopsPermit(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	old := m.permit(t)
	lifecycleResult(t, m.f.run("--json", "takeover", m.task, "--actor", "human:mark", "--reason", "Inspect task before merging"), "task.takeover")
	m.refuseRecheck(t, old, "hand-off reservation")
}

func TestPreApprovalRehearsalEpicMergePersonWaivesChecks(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true, func(raw string) string {
		return strings.Replace(raw, "[lanes.assured]\nchecks = ['unit']", "[lanes.assured]\nchecks = ['evidence', 'unit']", 1) + "\n[checks.evidence]\nrun = ['true']\ntimeout = '1m'\nartifacts = ['work.go']\n"
	})
	original := m.permit(t)
	if len(original.CheckIDs) != 2 {
		t.Fatalf("original check receipts: %+v", original)
	}
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", m.task), "issue.show")
	var unitID string
	for _, raw := range shown["checks"].([]any) {
		check := raw.(map[string]any)
		if check["name"] == "unit" {
			unitID = check["start"].(map[string]any)["id"].(string)
		}
	}
	if unitID == "" {
		t.Fatal("missing unit check receipt")
	}
	waived := waiveSuccess(t, waiveForTest(m.f, m.task, m.task+"\n", true, "--lane", "standard", "--idempotency-key", "waiver"))
	waiverID := waived["decision"].(map[string]any)["decision_id"]
	if err := os.Remove(keptTaskCheckPath(t, m.f, m.task)); err != nil {
		t.Fatal(err)
	}
	m.refuseRecheck(t, original, "permission changed")
	fresh := m.permit(t)
	if fresh.WaiverID != waiverID || fresh.CheckLane != "standard" || fresh.Lane != "assured" || !reflect.DeepEqual(fresh.CheckIDs, []string{unitID}) || len(fresh.ReviewIDs) != 3 || !reflect.DeepEqual(fresh.ReviewIDs, original.ReviewIDs) || fresh.RollbackDigest == "" {
		t.Fatalf("person's waiver binding: %+v", fresh)
	}
	assertWaivedEpicStatusLane(t, m, "before attempt")
	ctx := context.Background()
	attempt, err := mergework.RecordEpicMergeAttempt(ctx, m.options, fresh, m.runner(t))
	if err != nil || !reflect.DeepEqual(attempt.Permit, fresh) {
		t.Fatalf("waived merge attempt: %+v, %v", attempt, err)
	}
	assertWaivedEpicStatusLane(t, m, "pending observation")
	m.mergedResponse(attempt)
	observed, err := mergework.ObserveEpicMerge(ctx, m.options, attempt.ID, m.runner(t))
	if err != nil || !observed.InEpic {
		t.Fatalf("waived merge observation: %+v, %v", observed, err)
	}
	assertWaivedEpicReceipt(t, m, attempt, observed)
	assertWaivedEpicStatusLane(t, m, "counted observation")
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild waived merge: %#v", rebuilt)
	}
	assertWaivedEpicReceipt(t, m, attempt, observed)
	assertWaivedEpicStatusLane(t, m, "after rebuild")
}

func assertWaivedEpicStatusLane(t *testing.T, m *epicPermitFixture, phase string) {
	t.Helper()
	board, _ := lifecycleResult(t, m.f.run("--json", "status"), "project.status")
	for _, epic := range board["in_progress"].(map[string]any)["epics"].([]any) {
		for _, raw := range epic.(map[string]any)["tasks"].([]any) {
			row := raw.(map[string]any)
			if row["id"] == m.task {
				if row["lane"] != "standard" {
					t.Errorf("%s: status task=%s lane=%v want=standard", phase, m.task, row["lane"])
				}
				return
			}
		}
	}
	t.Fatalf("%s: status missing %s", phase, m.task)
}

func assertWaivedEpicReceipt(t *testing.T, m *epicPermitFixture, attempt epicmerge.Attempt, observed epicmerge.Observation) {
	t.Helper()
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", m.task), "issue.show")
	issue := shown["issue"].(map[string]any)
	if issue["status"] != "in_epic" || issue["status_category"] != "started" || shown["working"] != nil || shown["kept"] != nil || shown["completion"] != nil || shown["approval"].(map[string]any)["state"] != "not-required" {
		t.Fatalf("waived merge state: %v", shown)
	}
	raw, err := json.Marshal(shown["epic_merge"])
	if err != nil {
		t.Fatal(err)
	}
	var receipt epicmerge.Receipt
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	p, want := receipt.Attempt.Permit, attempt.Permit
	if receipt.Attempt.ID != attempt.ID || receipt.Attempt.Attribution != epicmerge.Attribution || p.Lane != want.Lane || p.CheckLane != want.CheckLane || p.WaiverID != want.WaiverID || !reflect.DeepEqual(p.CheckIDs, want.CheckIDs) || !reflect.DeepEqual(p.ReviewIDs, want.ReviewIDs) || receipt.Observation == nil || !reflect.DeepEqual(*receipt.Observation, observed) {
		t.Fatalf("waived merge lost evidence: %+v", receipt)
	}
}
