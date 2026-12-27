package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/approvalwork"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewcomment"
	"github.com/mbell-nzl/fid/internal/reviewpost"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestDefaultBehindJudgeReveal(t *testing.T) {
	t.Parallel()
	for _, trigger := range []string{"approve", "hold", "merge", "automatic", "earlier-approval", "middle-approval"} {
		for _, updates := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/updates=%d", trigger, updates), func(t *testing.T) {
				t.Parallel()
				f, task, judge := behindJudgeFixture(t)
				callHandoff := ""
				if trigger == "earlier-approval" {
					approveSuccess(t, approveForTest(f, task, task+"\n", true))
					shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
					callHandoff = shown["handoff"].(map[string]any)["id"].(string)
				}
				for update := range updates {
					behindJudgeUpdate(t, f, task, update, false)
					if trigger == "middle-approval" && update == 0 {
						approveSuccess(t, approveForTest(f, task, task+"\n", true))
						shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
						callHandoff = shown["handoff"].(map[string]any)["id"].(string)
					}
				}
				assertBehindJudge(t, f, task, judge, callHandoff == "", callHandoff, "MERGE", "", false)
				shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
				h := shown["handoff"].(map[string]any)
				if callHandoff == "" {
					callHandoff = h["id"].(string)
				}
				verdict := "MERGE"
				switch trigger {
				case "approve":
					approveSuccess(t, approveForTest(f, task, task+"\n", true))
				case "hold":
					verdict = "HOLD"
					lifecycleResult(t, f.run("--json", "hold", task, "--actor", "human:mark", "--reason", "Inspect updated work", "--idempotency-key", "updated-hold"), "task.hold")
				case "automatic":
					intent := recordAutomaticIntent(t, f, task, h)
					lifecycleResult(t, f.run("--json", "merge", "finish", intent, "--outcome", "merged", "--merge-commit", doneFacts(t, f, task).PR.MergeCommit, "--actor", "agent:loop"), "merge.finish")
				}
				// Observing a merge must keep an automatic merge sealed, and must
				// preserve an earlier approval or HOLD as the first comparison.
				recordBehindMerge(t, f, task)
				sealed := trigger == "automatic" || trigger == "merge"
				attribution := "manual"
				if trigger == "automatic" {
					attribution = "automatic"
				}
				for _, phase := range []string{"live", "rebuilt", "imported"} {
					if phase == "rebuilt" {
						if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
							t.Fatal(err)
						}
					}
					if phase == "imported" {
						archive := filepath.Join(t.TempDir(), "judge.zip")
						lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
						target := gittest.NewWorkspace(t)
						lifecycleResult(t, executeCommandForTest(target, "--json", "export", "import", archive, "--repository", target, "--idempotency-key", "judge-import"), "export.import")
						// Reveal and canonical delivery also work without Git objects.
						assertBehindDelivery(t, target, judge, sealed)
						// Read currency and the digest using the recorded comparison's
						// objects, copied locally without a network command.
						runGitForTest(t, target, "fetch", f.workspace, "HEAD", "refs/remotes/origin/trunk:refs/remotes/origin/trunk")
						f.workspace = target
					}
					assertBehindJudge(t, f, task, judge, sealed, callHandoff, verdict, attribution, true)
				}
				postBehindJudge(t, f.workspace, judge, sealed)
			})
		}
	}
}

func postBehindJudge(t *testing.T, root, judge string, sealed bool) {
	t.Helper()
	posted := 0
	result, err := reviewpost.Round(t.Context(), root, fidmigrations.FS, judge, func(_ context.Context, args, _ []string) github.Result {
		if args[0] == "api" {
			return github.Result{Stdout: []byte("[]")}
		}
		for i, arg := range args {
			if arg == "--body-file" {
				body, err := os.ReadFile(args[i+1])
				if err != nil || !strings.Contains(string(body), "Shadow comparison") || !strings.Contains(string(body), "sentinel") {
					t.Errorf("incorrect delivered judge: %s %v", body, err)
				}
				posted++
				return github.Result{Stdout: []byte("https://github.com/mbell-nzl/fid/issues/63#issuecomment-123\n")}
			}
		}
		t.Errorf("unexpected comment request: %v", args)
		return github.Result{ExitCode: 1}
	})
	if err != nil || len(result.Pending) != 0 || (posted == 1) == sealed || (!sealed && len(result.Posted) != 1) {
		t.Fatalf("inherited judge delivery: %+v %v; posted=%d sealed=%t", result, err, posted, sealed)
	}
	if _, err := journal.RebuildWorkspace(root, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
}

func behindJudgeFixture(t *testing.T) (*statusFixture, string, string) {
	t.Helper()
	return behindJudgeFixtureForLane(t, "standard")
}

func behindJudgeFixtureForLane(t *testing.T, lane string) (*statusFixture, string, string) {
	t.Helper()
	f, task := mergePolicyFixture(t, lane)
	if lane == "assured" {
		stubOpenUpdatePR(t, f, task)
	}
	approveMergeFixture(t, f, task, lane)
	in := judgeInput("MERGE")
	delete(in, "lane_raise")
	r, _ := lifecycleResult(t, recordReviewTask(t, f, in, "judge", "agent:sol-judge", task), "review.record")
	return f, task, r["round"].(map[string]any)["id"].(string)
}

func behindJudgeUpdate(t *testing.T, f *statusFixture, task string, update int, edited bool) {
	t.Helper()
	other := gittest.AddWorktree(t, f.workspace)
	runGitForTest(t, other, "checkout", "--detach", "origin/trunk")
	writeBackupTestFile(t, filepath.Join(other, "unrelated.txt"), fmt.Sprintf("Default update %d\n", update))
	runGitForTest(t, other, "add", "unrelated.txt")
	runGitForTest(t, other, "commit", "-m", "Advance default")
	runGitForTest(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	claimed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if claimed["kind"] != "rework" || claimed["rework"].(map[string]any)["cause"] != "default-behind" {
		t.Fatalf("expected default update: %v", claimed)
	}
	runGitForTest(t, f.workspace, "merge", "--no-edit", "origin/trunk")
	if edited {
		writeBackupTestFile(t, filepath.Join(f.workspace, "edited.txt"), "Changed implementation during update\n")
		runGitForTest(t, f.workspace, "add", "edited.txt")
		runGitForTest(t, f.workspace, "commit", "-m", "Edit during update")
	}
	reviewHandoffTask(t, f, fmt.Sprintf("updated-handoff-%d", update), task)
}

func recordBehindMerge(t *testing.T, f *statusFixture, task string) {
	t.Helper()
	facts := doneFacts(t, f, task)
	conn, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	h, err := reviewrecord.LatestHandoff(conn, task)
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	_, err = mergework.RecordMerge(mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, TaskID: task, Actor: "agent:finisher", Clock: f.clock}, h.ID, *facts.PR, facts.HeadTree)
	if err != nil {
		t.Fatal(err)
	}
}

func assertBehindJudge(t *testing.T, f *statusFixture, task, judge string, sealed bool, handoff, verdict, attribution string, merged bool) {
	t.Helper()
	assertBehindDelivery(t, f.workspace, judge, sealed)
	assertBehindApproval(t, f, task, sealed)
	for _, surface := range []struct{ command, operation, field string }{
		{"show", "issue.show", "judge_rounds"}, {"review", "review.list", "rounds"},
	} {
		args := []string{"--json", surface.command, task}
		if surface.command == "review" {
			args = []string{"--json", "review", "list", task}
		}
		fields, _ := lifecycleResult(t, f.run(args...), surface.operation)
		found := false
		for _, raw := range fields[surface.field].([]any) {
			r := raw.(map[string]any)
			if r["id"] != judge {
				continue
			}
			found = true
			if r["current"] != true || (r["sealed"] == true) != sealed {
				t.Errorf("%s: judge currency or sealing: %v", surface.command, r)
			}
			if !sealed && handoff != "" {
				c, ok := r["person_call"].(map[string]any)
				if !ok || c["handoff_id"] != handoff || c["verdict"] != verdict || r["agrees"] != (verdict == "MERGE") {
					t.Errorf("%s: judge lost first-call comparison: %v", surface.command, r)
				}
			}
		}
		if !found {
			t.Fatalf("%s omitted judge %s: %v", surface.command, judge, fields)
		}
	}
	if merged {
		status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
		entries := status["merged"].([]any)
		if len(entries) != 1 {
			t.Fatalf("merged entries: %v", entries)
		}
		r := entries[0].(map[string]any)
		if (r["judge_sealed"] == true) != sealed || r["attribution"] != attribution || (r["automatic"] == true) != (attribution == "automatic") || sealed && (r["judge_call"] != nil || r["judge_agrees"] != nil) || !sealed && (r["judge_call"] != "MERGE" || r["judge_agrees"] != (verdict == "MERGE")) {
			t.Errorf("merged digest lost inherited judge or attribution: %v", r)
		}
	}
}

func assertBehindApproval(t *testing.T, f *statusFixture, task string, sealed bool) {
	t.Helper()
	confirmed := false
	_, err := approvalwork.Record(approvalwork.Options{
		WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, TaskID: task,
		Actor: "human:mark", Reason: "Inspect approval view", Clock: f.clock,
		Confirm: func(p approvalwork.Preview) (bool, error) {
			confirmed = true
			if strings.Contains(p.Streams["judge"], "MERGE") == sealed {
				t.Errorf("approval view lost judge visibility: %v", p.Streams)
			}
			return false, nil
		},
	})
	var cancelled *approvalwork.Cancelled
	if !confirmed || !errors.As(err, &cancelled) {
		t.Fatalf("approval preview: %v", err)
	}
}

func assertBehindDelivery(t *testing.T, root, judge string, sealed bool) {
	t.Helper()
	conn, err := reviewwork.OpenProjection(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	subject, err := reviewcomment.ReadSubject(conn, judge)
	if sealed {
		if !errors.Is(err, reviewcomment.ErrSealed) {
			t.Errorf("canonical judge leaked: %v %v", subject, err)
		}
	} else if err != nil || !strings.Contains(subject.Body, "Shadow comparison") || !strings.Contains(subject.Body, "sentinel") {
		t.Errorf("canonical judge not revealed: %v %v", subject, err)
	}
	pending, err := reviewpost.Pending(conn)
	if err != nil || (len(pending[judge]) > 0) == sealed {
		t.Errorf("judge delivery pending: %v %v; sealed=%t", pending, err, sealed)
	}
}

func TestDefaultBehindJudgeOrdinaryHandoffStaysSealed(t *testing.T) {
	t.Parallel()
	f, task, judge := behindJudgeFixture(t)
	behindJudgeUpdate(t, f, task, 0, false)
	lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "ordinary-rework", "human:courier", task), "review.record")
	prepareSecondReviewHandoff(t, f, task)
	reviewHandoffTask(t, f, "ordinary-handoff", task)
	lifecycleResult(t, f.run("--json", "hold", task, "--actor", "human:mark", "--reason", "Call on ordinary hand-off"), "task.hold")
	for range 2 {
		assertBehindDelivery(t, f.workspace, judge, true)
		if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
			t.Fatal(err)
		}
	}
}
