//go:build fid_epic_rehearsal

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalRedMainDuringFetchStopsRun(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"verify", "record"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			base := m.request.Base
			key := "actions/runs?head_sha=" + base + "&per_page=100&page=1&branch=trunk&event=push"
			runs := m.remote[key].(map[string]any)["runs"].([]github.WorkflowRun)
			runs[0].Conclusion = "failure"
			newer := practiceHistoryCommit(t, m, base+"^{tree}", "Independent green default advance", base)
			runner := m.runner(t)
			fetched := false
			duringFetch := func(ctx context.Context, args, env []string) github.Result {
				response := runner(ctx, args, env)
				if len(args) > 5 && args[5] == "repos/"+practiceRepo+"/"+key {
					// Another worktree fetches after the red result was read.
					identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", newer)
					m.greenDefault(t, newer)
					fetched = true
				}
				return response
			}
			var result commandExecutionResult
			if route == "verify" {
				result = runEpicLoopCommand(m, newEpicMergeVerifyCommand(duringFetch), m.epic, m.request.Target.RunID, "--actor", "agent:loop")
			} else {
				req := m.request
				result = runEpicLoopCommand(m, newEpicMergeRecordCommand(duringFetch), m.task, "--actor", "agent:loop", "--handoff", req.HandoffID, "--head", req.Head, "--base", req.Base, "--pr", req.PR, "--run-id", req.Target.RunID, "--branch", req.Target.Branch)
			}
			if !fetched || result.err == nil || !strings.Contains(result.stderr, "default branch CI is not green") {
				t.Fatalf("concurrent fetch did not encounter red CI: %#v", result)
			}
			assertRunStopped(t, m, "default branch CI", base, "ci run 1 attempt 1: failure", "fid merge clear")
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			assertRunStopped(t, m, base, "fid merge clear")
			verify := func() error {
				return mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t))
			}
			if err := verify(); err == nil || !strings.Contains(err.Error(), base) {
				t.Fatalf("green advancement escaped the recorded stop: %v", err)
			}
			lifecycleResult(t, m.f.run("--json", "merge", "clear", "--actor", "human:mark", "--reason", "Investigated the failed CI"), "merge.clear")
			if err := verify(); err != nil {
				t.Fatalf("green advancement refused after person cleared the stop: %v", err)
			}
			assertRunCurrent(t, m)
		})
	}
}

// A remote advance during green CI observation invalidates the verified
// branch tips even if no worktree has fetched the new commit yet.
func TestPreApprovalRehearsalVerifyRechecksTipsAfterDefaultCI(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	base := m.request.Base
	newer := practiceHistoryCommit(t, m, base+"^{tree}", "Independent default advance", base)
	key := "actions/runs?head_sha=" + base + "&per_page=100&page=1&branch=trunk&event=push"
	runner := m.runner(t)
	advanced := false
	before := startEventCount(t, m.f.workspace)
	err := mergework.VerifyEpicRunForWork(t.Context(), m.options, m.epic, m.request.Target.RunID, func(ctx context.Context, args, env []string) github.Result {
		response := runner(ctx, args, env)
		if len(args) > 5 && args[5] == "repos/"+practiceRepo+"/"+key {
			m.greenDefault(t, newer)
			advanced = true
		}
		return response
	})
	if !advanced || err == nil || !strings.Contains(err.Error(), "default branch tip changed to "+newer) {
		t.Fatalf("branch verification accepted a stale tip after green CI: advanced=%v, err=%v", advanced, err)
	}
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("an unfetched advance recorded a stop")
	}
	assertRunCurrent(t, m)
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", newer)
	if err := mergework.VerifyEpicRunForWork(t.Context(), m.options, m.epic, m.request.Target.RunID, runner); err != nil {
		t.Fatalf("verification did not resume after fetching: %v", err)
	}
}

// Merge permission must establish the default tip before interpreting its CI.
// A failed workflow on an already superseded commit must not latch a stop
// from an observation that could not establish that commit as the tip.
func TestPreApprovalRehearsalPermitChecksDefaultTipBeforeCI(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	base := m.request.Base
	newer := practiceHistoryCommit(t, m, base+"^{tree}", "Independent green default advance", base)
	key := "actions/runs?head_sha=" + base + "&per_page=100&page=1&branch=trunk&event=push"
	runs := m.remote[key].(map[string]any)["runs"].([]github.WorkflowRun)
	runs[0].Conclusion = "failure"
	runner := m.runner(t)
	advanced := false
	before := startEventCount(t, m.f.workspace)
	attempt, err := mergework.RecordEpicTaskMerge(t.Context(), m.options, m.request, func(ctx context.Context, args, env []string) github.Result {
		response := runner(ctx, args, env)
		if len(args) == 7 && args[0] == "pr" && args[1] == "view" && strings.Contains(args[6], "isDraft") {
			m.greenDefault(t, newer)
			advanced = true
		}
		return response
	})
	if !advanced || attempt.ID != "" || err == nil || !strings.Contains(err.Error(), "default branch tip changed to "+newer) {
		t.Fatalf("merge permission used an unconfirmed default tip: advanced=%v, attempt=%s, err=%v", advanced, attempt.ID, err)
	}
	if startEventCount(t, m.f.workspace) != before {
		t.Fatal("an unconfirmed default tip recorded a stop or merge attempt")
	}
	assertRunCurrent(t, m)
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", newer)
	if err := mergework.VerifyEpicRunForWork(t.Context(), m.options, m.epic, m.request.Target.RunID, runner); err != nil {
		t.Fatalf("verification did not resume after fetching: %v", err)
	}
}

func TestPreApprovalRehearsalUnrelatedDefaultHistoryStopsRun(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	base := m.request.Base
	unrelated := practiceHistoryCommit(t, m, base+"^{tree}", "Replacement default history")
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", unrelated)
	verify := func() commandExecutionResult {
		return runEpicLoopCommand(m, newEpicMergeVerifyCommand(m.runner(t)), m.epic, m.request.Target.RunID, "--actor", "agent:loop")
	}
	before := startEventCount(t, m.f.workspace)
	if stale := verify(); stale.err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("unconfirmed replacement was accepted or stopped the run: %#v", stale)
	}
	assertRunCurrent(t, m)
	m.greenDefault(t, unrelated)
	// The old graph capture was remotely confirmed, but another fetch
	// then restored the original branch before the stop could be recorded.
	runner := m.runner(t)
	restored := false
	duringConfirmation := func(ctx context.Context, args, env []string) github.Result {
		response := runner(ctx, args, env)
		if len(args) > 5 && strings.HasPrefix(args[5], "repos/"+practiceRepo+"/git/ref/heads/epic") {
			identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
			m.greenDefault(t, base)
			restored = true
		}
		return response
	}
	err := mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, duringConfirmation)
	if !restored || err == nil || startEventCount(t, m.f.workspace) != before {
		t.Fatalf("stale graph observation was accepted or persisted: %v, restored=%v", err, restored)
	}
	assertRunCurrent(t, m)
	if result := verify(); result.err != nil {
		t.Fatalf("restored branch should allow a retry: %#v", result)
	}
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", unrelated)
	m.greenDefault(t, unrelated)
	if result := verify(); result.err == nil || !strings.Contains(result.stderr, unrelated) {
		t.Fatalf("unrelated default history was not refused: %#v", result)
	}
	assertRunStopped(t, m, "no longer descends from run base", unrelated, base, "withdraw")
	if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	assertRunStopped(t, m, unrelated, "withdraw")

	// Even restoring the original branch cannot erase the observed violation.
	identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", base)
	m.greenDefault(t, base)
	if result := verify(); result.err == nil || !strings.Contains(result.stderr, unrelated) {
		t.Fatalf("restoring the default branch resumed the stopped run: %#v", result)
	}
	assertRunStopped(t, m, unrelated, "withdraw")
}

func TestPreApprovalRehearsalUnavailableDefaultHistoryDoesNotStopRun(t *testing.T) {
	t.Parallel()
	for _, problem := range []string{"shallow", "missing parent"} {
		t.Run(problem, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			base := m.request.Base
			root := m.f.workspace
			var tip string
			if problem == "shallow" {
				tip = practiceHistoryCommit(t, m, base+"^{tree}", "Default advance", base)
				writeBackupTestFile(t, filepath.Join(root, ".git", "shallow"), tip+"\n")
			} else {
				parent := practiceHistoryCommit(t, m, base+"^{tree}", "Missing parent", base)
				tip = practiceHistoryCommit(t, m, base+"^{tree}", "Default advance", parent)
				if err := os.Remove(filepath.Join(root, ".git", "objects", parent[:2], parent[2:])); err != nil {
					t.Fatal(err)
				}
			}
			identityGit(t, root, "update-ref", "refs/remotes/origin/trunk", tip)
			m.greenDefault(t, tip)
			before := startEventCount(t, root)
			verify := func() error {
				return mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t))
			}
			if err := verify(); err == nil || startEventCount(t, root) != before {
				t.Fatalf("unavailable history was accepted or latched as a stop: %v", err)
			}
			assertRunCurrent(t, m)
			if problem == "shallow" {
				if err := os.Remove(filepath.Join(root, ".git", "shallow")); err != nil {
					t.Fatal(err)
				}
			}
			identityGit(t, root, "update-ref", "refs/remotes/origin/trunk", base)
			m.greenDefault(t, base)
			if err := verify(); err != nil {
				t.Fatalf("available history refused after recovery: %v", err)
			}
			assertRunCurrent(t, m)
		})
	}
}

func TestPreApprovalRehearsalRedMainDuringReapprovalStopsRun(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"verify", "record"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "routine", "work.md", false, false, true)
			base := m.request.Base
			runID := m.request.Target.RunID
			observedApproval := runID
			if route == "record" {
				observedApproval = renewStopTestApproval(t, m, "First additional criterion", 1)
			}
			key := "actions/runs?head_sha=" + base + "&per_page=100&page=1&branch=trunk&event=push"
			runs := m.remote[key].(map[string]any)["runs"].([]github.WorkflowRun)
			runs[0].Conclusion = "failure"
			newer := practiceHistoryCommit(t, m, base+"^{tree}", "Independent green default advance", base)
			runner := m.runner(t)
			reapproved := false
			duringApproval := func(ctx context.Context, args, env []string) github.Result {
				response := runner(ctx, args, env)
				if len(args) > 5 && args[5] == "repos/"+practiceRepo+"/"+key {
					identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", newer)
					m.greenDefault(t, newer)
					newApproval := renewStopTestApproval(t, m, "Additional criterion confirmed", 2)
					reapproved = newApproval != observedApproval
					assertRunCurrent(t, m)
					// Admission must reject an approval that was never recorded.
					assertUnknownStopApprovalRefused(t, m, runs)
				}
				return response
			}
			var err error
			if route == "verify" {
				err = mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, runID, duringApproval)
			} else {
				_, err = mergework.RecordEpicTaskMerge(context.Background(), m.options, m.request, duringApproval)
			}
			if !reapproved || err == nil || !strings.Contains(err.Error(), "default branch CI is not green") {
				t.Fatalf("expected red CI and renewed approval: %v, reapproved=%v", err, reapproved)
			}
			assertObservedRedStop(t, m, observedApproval, base)
			assertRunStopped(t, m, "default branch CI", base, "ci run 1 attempt 1: failure", "fid merge clear")
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			assertObservedRedStop(t, m, observedApproval, base)
			verify := func() error {
				return mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, runID, m.runner(t))
			}
			if err := verify(); err == nil || !strings.Contains(err.Error(), base) {
				t.Fatalf("renewed approval escaped the original red stop: %v", err)
			}
			lifecycleResult(t, m.f.run("--json", "merge", "clear", "--actor", "human:mark", "--reason", "Investigated the failed CI"), "merge.clear")
			if err := verify(); err != nil {
				t.Fatalf("verified green branch refused after clear: %v", err)
			}
			assertRunCurrent(t, m)
		})
	}
}

func renewStopTestApproval(t *testing.T, m *epicPermitFixture, criterion string, ordinal int) string {
	t.Helper()
	addPlanCriterion(t, m.f, m.task, criterion, ordinal)
	result := runPreApproval(m.f, preApprovalRunner(t, m.f, "success"), "human:mark", m.epic, "yes current\n"+m.epic+"\n", true, true)
	if result.err != nil {
		t.Fatalf("reapproval: %#v", result)
	}
	return decodeCanonicalResult(t, result.stdout)["reapproval"].(map[string]any)["id"].(string)
}

func assertUnknownStopApprovalRefused(t *testing.T, m *epicPermitFixture, runs []github.WorkflowRun) {
	t.Helper()
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, q)
	now := m.f.clock().UTC().Truncate(time.Second)
	ci, err := github.ValidateDefaultCI(github.Repository{Owner: "example", Name: "practice"}, "trunk", m.request.Base, runs)
	if err != nil {
		t.Fatal(err)
	}
	stop := epicrun.ObservedStop{ID: "ERS-abcdef", RunID: m.request.Target.RunID, ApprovalID: "ERA-unknown", Repository: practiceRepo,
		Default: policy.Source{Ref: "origin/trunk", Commit: m.request.Base}, Epic: policy.Source{Ref: "origin/" + m.request.Target.Branch, Commit: m.request.Base},
		Kind: epicrun.MainCIRed, Reason: (&github.DefaultCIRed{CI: ci}).Error(), CI: runs, Actor: "agent:loop", At: now.Format(time.RFC3339)}
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "epic.run-stopped", CommandName: "merge.epic-verify", OccurredAt: now,
		ActorV2:   journal.EventActor{ActorType: "agent", ActorID: "loop", Producer: "fid-standalone", ProvenanceRef: "test"},
		Aggregate: journal.Aggregate{ID: stop.ID, Type: "epic-run-stop", Sequence: 1},
		Effects:   []journal.Effect{{Op: "insert", Table: "epic_run_stops", PK: map[string]any{"id": stop.ID}, Values: map[string]any{"epic_run_id": stop.RunID, "record_json": encodeTestJSON(t, stop)}}}}
	history, err := epicrun.ReadReapprovals(q, stop.RunID)
	if err != nil || len(history) == 0 {
		t.Fatalf("expected renewed approval: %v, %v", history, err)
	}
	stop.ApprovalID = history[len(history)-1].ID
	event.Effects[0].Values["record_json"] = encodeTestJSON(t, stop)
	if err := journal.DryRunProjectEvent(q, event); err != nil {
		t.Fatalf("valid stop event refused: %v", err)
	}
	stop.ApprovalID = "ERA-unknown"
	event.Effects[0].Values["record_json"] = encodeTestJSON(t, stop)
	if err := journal.DryRunProjectEvent(q, event); err == nil {
		t.Fatal("stop with unknown approval was accepted")
	}
}

func assertObservedRedStop(t *testing.T, m *epicPermitFixture, approval, commit string) {
	t.Helper()
	q, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, q)
	stop, err := epicrun.ActiveObservedStop(q, m.request.Target.RunID)
	if err != nil || stop == nil || stop.ApprovalID != approval || stop.Default.Commit != commit || len(stop.CI) != 1 || stop.CI[0].Conclusion != "failure" {
		t.Fatalf("original red CI observation was lost: %+v, %v", stop, err)
	}
}

func TestPreApprovalRehearsalRetargetedPRDuringFetchStopsRun(t *testing.T) {
	t.Parallel()
	for _, route := range []string{"verify", "record"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
			base := m.request.Base
			newer := practiceHistoryCommit(t, m, base+"^{tree}", "Independent default advance", base)
			pr := m.remote["pr"].(map[string]any)
			pr["baseRefName"] = "trunk"
			runner := m.runner(t)
			fetched := false
			duringFetch := func(ctx context.Context, args, env []string) github.Result {
				response := runner(ctx, args, env)
				if !fetched && len(args) > 1 && args[0] == "pr" && args[1] == "view" {
					identityGit(t, m.f.workspace, "update-ref", "refs/remotes/origin/trunk", newer)
					m.greenDefault(t, newer)
					pr["baseRefName"] = m.request.Target.Branch
					if route == "verify" {
						renewStopTestApproval(t, m, "Additional criterion confirmed after PR repair", 1)
						assertRunCurrent(t, m)
					}
					fetched = true
				}
				return response
			}
			var err error
			if route == "verify" {
				err = mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, duringFetch)
			} else {
				_, err = mergework.RecordEpicTaskMerge(context.Background(), m.options, m.request, duringFetch)
			}
			if !fetched || err == nil || !strings.Contains(err.Error(), "base-branch mismatch") {
				t.Fatalf("expected retargeted PR: %v, fetched=%v", err, fetched)
			}
			assertRunStopped(t, m, m.request.PR, "base-branch mismatch", "got trunk", "withdraw")
			if rebuilt := m.f.run("rebuild"); rebuilt.err != nil {
				t.Fatalf("rebuild: %#v", rebuilt)
			}
			if err := mergework.VerifyEpicRunForWork(context.Background(), m.options, m.epic, m.request.Target.RunID, m.runner(t)); err == nil || !strings.Contains(err.Error(), "base-branch mismatch") {
				t.Fatalf("repairing the PR and fetching eclipsed the stop: %v", err)
			}
			assertRunStopped(t, m, m.request.PR, "withdraw")
		})
	}
}
