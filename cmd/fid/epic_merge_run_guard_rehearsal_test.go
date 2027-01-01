//go:build fid_epic_rehearsal

package main

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalEpicTaskMergeRunGuard(t *testing.T) {
	t.Parallel()
	t.Run("pending and uncounted", func(t *testing.T) {
		t.Parallel()
		first, task := epicMergePair(t)
		// A person can take over work in a different worktree even while
		// the sequential scheduler would wait. Give that task real checks,
		// a hand-off and reviews so only the merge guard can refuse it.
		second := secondEpicMergeFixture(t, first, task, first.request.Base, true)
		permit := second.permit(t)
		assertSecondEpicMergeAdmission(t, second, permit, "")
		attempt, err := mergework.RecordEpicMergeAttempt(context.Background(), first.options, first.permit(t), first.runner(t))
		if err != nil {
			t.Fatal(err)
		}
		assertSecondEpicMergeRefused(t, second, permit, attempt.ID)
		first.mergedResponse(attempt)
		// A retargeted merge leaves the epic branch at its original base.
		first.remote["pr"].(map[string]any)["baseRefName"] = "other"
		first.remote["git/ref/heads/"+url.PathEscape(first.request.Target.Branch)] = practiceBranchRef(first.request.Target.Branch, first.request.Base)
		observed, err := mergework.ObserveEpicMerge(context.Background(), first.options, attempt.ID, first.runner(t))
		if err == nil || observed.ID == "" || observed.InEpic {
			t.Fatalf("expected durable uncounted observation: %+v, %v", observed, err)
		}
		assertSecondEpicMergeRefused(t, second, permit, attempt.ID)
		if rebuilt := first.f.run("rebuild"); rebuilt.err != nil {
			t.Fatalf("rebuild: %#v", rebuilt)
		}
		assertSecondEpicMergeRefused(t, second, permit, attempt.ID)
	})
	t.Run("verified", func(t *testing.T) {
		t.Parallel()
		first, task := epicMergePair(t)
		attempt, err := mergework.RecordEpicMergeAttempt(context.Background(), first.options, first.permit(t), first.runner(t))
		if err != nil {
			t.Fatal(err)
		}
		// Use an actual two-parent commit in the temporary Git repository
		// as the second task's new base after the first merge is counted.
		merged := strings.TrimSpace(identityGit(t, first.f.workspace, "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "-c", "commit.gpgsign=false",
			"commit-tree", first.tree, "-p", first.request.Base, "-p", first.request.Head, "-m", "Merge first task"))
		first.mergedResponse(attempt)
		first.remote["pr"].(map[string]any)["mergeCommit"] = map[string]any{"oid": merged}
		first.remote["git/commits/"+merged] = map[string]any{"sha": merged, "tree": first.tree, "parents": []string{first.request.Base, first.request.Head}}
		first.remote["git/ref/heads/"+url.PathEscape(first.request.Target.Branch)] = practiceBranchRef(first.request.Target.Branch, merged)
		observed, err := mergework.ObserveEpicMerge(context.Background(), first.options, attempt.ID, first.runner(t))
		if err != nil || !observed.InEpic {
			t.Fatalf("first merge did not count: %+v, %v", observed, err)
		}
		second := secondEpicMergeFixture(t, first, task, merged, false)
		permit := second.permit(t)
		assertSecondEpicMergeAdmission(t, second, permit, "")
		before := startEventCount(t, second.f.workspace)
		next, err := mergework.RecordEpicMergeAttempt(context.Background(), second.options, permit, second.runner(t))
		if err != nil || next.ID == "" || next.Permit.TaskID != second.task || startEventCount(t, second.f.workspace) != before+1 {
			t.Fatalf("verified first merge prevented the second attempt: %+v, %v", next, err)
		}
	})
}

func epicMergePair(t *testing.T) (*epicPermitFixture, string) {
	t.Helper()
	return epicMergePairWithWork(t, func(f *statusFixture) string {
		return reportCommit(t, f, "work.go")
	})
}

func epicMergePairWithWork(t *testing.T, work func(*statusFixture) string, policyEdits ...func(string) string) (*epicPermitFixture, string) {
	t.Helper()
	var second string
	first := newEpicPermitFixtureWithWork(t, "human:mark", "assured", true, true, true, nil, func(f *statusFixture, epic, _ string) {
		created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "Second work", "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "second-task"), "issue.create")
		second = created["issue"].(map[string]any)["id"].(string)
	}, work, policyEdits...)
	return first, second
}

func secondEpicMergeFixture(t *testing.T, first *epicPermitFixture, task, base string, takeover bool) *epicPermitFixture {
	t.Helper()
	return secondEpicMergeFixtureWithWork(t, first, task, base, takeover, func(f *statusFixture) string {
		return reportCommit(t, f, "second.go")
	})
}

func secondEpicMergeFixtureWithWork(t *testing.T, first *epicPermitFixture, task, base string, takeover bool, work func(*statusFixture) string) *epicPermitFixture {
	t.Helper()
	return nextEpicMergeFixtureWithWork(t, first, task, base, takeover, 64, "second", work)
}

func nextEpicMergeFixtureWithWork(t *testing.T, previous *epicPermitFixture, task, base string, takeover bool, number int64, name string, work func(*statusFixture) string) *epicPermitFixture {
	t.Helper()
	f := *previous.f
	f.t = t
	f.workspace = gittest.AddWorktree(t, previous.f.workspace)
	identityGit(t, f.workspace, "checkout", "--detach", base)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/"+previous.request.Target.Branch, base)
	actor := "agent:builder"
	var hold string
	if takeover {
		actor = "human:mark"
		taken, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", actor, "--model", "codex/gpt-6.1-sol", "--reason", "Prepare second task independently for the merge guard rehearsal"), "task.takeover")
		hold = taken["hold_id"].(string)
	} else {
		hold = claimReportTask(t, &f, previous.epic, task)
	}
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", actor, "--idempotency-key", name+"-start"), "task.start")
	head := work(&f)
	pr := &github.PullRequest{Number: number, URL: fmt.Sprintf("https://github.com/example/practice/pull/%d", number), State: "OPEN", HeadSHA: head, BaseSHA: base, BaseRef: previous.request.Target.Branch, Body: "## Rollback\nRevert the " + name + " merge."}
	facts := doneeval.GitHubFacts{PR: pr}
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", actor, "--idempotency-key", name+"-check"), "check.execute")
	handoff, _ := lifecycleResult(t, runEpicTargetHandoff(t, &f, doneRunner(t, facts, nil), "--json", "handoff", "--hold", hold, "--actor", actor, "--idempotency-key", name+"-handoff", "--pr", pr.URL), "task.handoff")
	lifecycleResult(t, recordReviewTask(t, &f, reviewInput(), name+"-primary", "agent:reviewer", task), "review.record")
	separate := reviewInput()
	separate["stream"] = "separate"
	separate["reviewer"].(map[string]any)["session_id"] = name + "-separate-session"
	lifecycleResult(t, recordReviewTask(t, &f, separate, name+"-separate", "agent:reviewer", task), "review.record")
	judge := judgeInput("MERGE")
	delete(judge, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, &f, judge, name+"-judge", "agent:sol-judge", task), "review.record")
	options := previous.options
	options.WorkspaceRoot, options.TaskID = f.workspace, task
	next := &epicPermitFixture{f: &f, epic: previous.epic, task: task, options: options,
		request: mergework.EpicMergeRequest{HandoffID: handoff["handoff_id"].(string), PR: pr.URL, Head: head, Base: base, Target: previous.request.Target},
		facts:   facts, tree: strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", head+"^{tree}"))}
	next.remote = next.greenResponses(t)
	previousPR, err := github.ParsePRURL(previous.request.PR)
	if err != nil {
		t.Fatal(err)
	}
	next.remote[fmt.Sprintf("pr/%d", previousPR.Number)] = previous.remote["pr"]
	previous.remote[fmt.Sprintf("pr/%d", number)] = next.remote["pr"]
	next.greenDefault(t, previous.request.Base)
	return next
}

// Admission is checked against a separately obtained permit, not a permit
// fabricated from the first task's evidence.
func assertSecondEpicMergeAdmission(t *testing.T, second *epicPermitFixture, permit mergework.EpicMergePermit, blockedBy string) {
	t.Helper()
	conn, err := reviewwork.OpenProjection(second.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	at := second.f.clock().UTC().Truncate(time.Second)
	a := epicmerge.Attempt{ID: "EMA-dry-run-second", Attribution: epicmerge.Attribution, Method: "merge", At: at.Format(time.RFC3339), Permit: permit}
	effect, err := journal.EpicMergeAttemptEffect(a)
	if err != nil {
		t.Fatal(err)
	}
	event := mergeAdmissionEvent(at, journal.EpicMergeAttemptFamily, journal.EpicMergeAttemptFamily, "epic-merge-attempt", a.ID, effect.Table, effect.Values)
	err = journal.DryRunProjectEvent(conn, event)
	if blockedBy == "" {
		if err != nil {
			t.Fatalf("otherwise eligible second attempt refused by admission: %v", err)
		}
	} else if err == nil || !strings.Contains(err.Error(), blockedBy) {
		t.Errorf("second attempt admission must refuse naming %s: %v", blockedBy, err)
	}
}

func assertSecondEpicMergeRefused(t *testing.T, second *epicPermitFixture, permit mergework.EpicMergePermit, blockedBy string) {
	t.Helper()
	before := startEventCount(t, second.f.workspace)
	got, err := mergework.PrepareEpicMerge(context.Background(), second.options, second.request, second.runner(t))
	if err == nil || !strings.Contains(err.Error(), blockedBy) || !reflect.DeepEqual(got, mergework.EpicMergePermit{}) {
		t.Errorf("second merge permission must refuse naming %s: %+v, %v", blockedBy, got, err)
	}
	assertSecondEpicMergeAdmission(t, second, permit, blockedBy)
	if startEventCount(t, second.f.workspace) != before {
		t.Fatal("refused second attempt changed the ledger")
	}
	assertEpicTaskState(t, second.f.workspace, second.task, "in_review")
}
