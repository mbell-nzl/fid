//go:build fid_epic_rehearsal

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func runPreApproval(f *statusFixture, runner github.Runner, actor, epic, answer string, inputTTY, errorTTY bool) commandExecutionResult {
	cmd := newRootCommandAt(f.workspace)
	group, _, _ := cmd.Find([]string{"epic"})
	old, _, _ := group.Find([]string{"pre-approve"})
	group.RemoveCommand(old)
	var out, errout bytes.Buffer
	input := strings.NewReader(answer)
	group.AddCommand(newEpicPreApproveCommand(func(stream any) bool {
		return stream == input && inputTTY || stream == &errout && errorTTY
	}, runner))
	cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, f.commandEnvironment()))
	cmd.SetOut(&out)
	cmd.SetErr(&errout)
	cmd.SetIn(input)
	cmd.SetArgs([]string{"--json", "epic", "pre-approve", epic, "--actor", actor, "--reason", "Reviewed plan"})
	err := cmd.Execute()
	// Existing task-target journeys stand in for the future loop's creation
	// and fetch of the branch at the approved starting commit. Re-approval
	// keeps the existing branch tip. No fixture contacts a real remote.
	if err == nil && out.Len() != 0 {
		result := decodeCanonicalResult(f.t, out.String())
		if result["reapproval"] == nil {
			run := result["run"].(map[string]any)
			identityGit(f.t, f.workspace, "update-ref", "refs/remotes/origin/"+run["branch"].(string), run["base"].(map[string]any)["commit"].(string))
		}
	}
	return commandExecutionResult{stdout: out.String(), stderr: errout.String(), err: err}
}

// The rehearsal tag deliberately drives the actual command and journal with a
// local fixture and an injected GitHub reader. It never contacts GitHub.
func TestPreApprovalRehearsalLifecycle(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml", "internal/epicrun/**"]`, "")
	runner := preApprovalRunner(t, f, "success")
	addPlanCriterion(t, f, task, "First requirement", 1)
	blocker, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Existing blocker", "--lane", "standard", "--actor", "human:mark", "--idempotency-key", "outside-blocker"), "issue.create")
	blockerID := blocker["issue"].(map[string]any)["id"].(string)
	linkPlanBlocker(t, f, blockerID, task)
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Installed usage", "--verifier", "review:code", "--after-landing", "Needs installation", "--actor", "human:mark", "--idempotency-key", "later"), "epic.validation.add")
	before := startEventCount(t, f.workspace)
	for _, tt := range []struct {
		actor   string
		in, err bool
	}{{"agent:builder", true, true}, {"human:mark", false, true}, {"human:mark", true, false}} {
		r := runPreApproval(f, runner, tt.actor, epic, epic+"\n", tt.in, tt.err)
		if r.err == nil || strings.Contains(r.stderr, "Type "+epic+" to pre-approve") || startEventCount(t, f.workspace) != before {
			t.Fatalf("unauthorized pre-approval: %#v", r)
		}
	}
	// The CLI rejects a non-person even when a later terminal check would
	// also reject the request. The domain boundary is exercised separately.
	if refused := runPreApproval(f, runner, "agent:builder", epic, epic+"\n", false, false); refused.err == nil || !strings.Contains(refused.stderr, "person") || startEventCount(t, f.workspace) != before {
		t.Fatalf("non-person pre-approval with redirected streams: %#v", refused)
	}
	for _, answer := range []string{"", "no\n", epic, epic + " \n", " " + epic + "\n"} {
		r := runPreApproval(f, runner, "human:mark", epic, answer, true, true)
		if r.err != nil || r.stdout != "" || !strings.Contains(r.stderr, "cancelled; nothing recorded") || startEventCount(t, f.workspace) != before {
			t.Fatalf("cancelled confirmation wrote a run: %#v", r)
		}
	}
	r := runPreApproval(f, runner, "human:mark", epic, epic+"\n", true, true)
	if r.err != nil {
		t.Fatalf("pre-approval: %#v", r)
	}
	var receipt struct {
		Result struct {
			Run epicrun.Record `json:"run"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &receipt); err != nil {
		t.Fatal(err)
	}
	run := receipt.Result.Run
	if run.Branch != "epic/"+epic || run.Base.Commit != strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/trunk")) || run.Actor != "human:mark" || !run.InstallIndependent || len(run.CI) != 1 {
		t.Fatalf("run receipt = %+v", run)
	}
	preview, _, prompt := strings.Cut(strings.Join(strings.Fields(r.stderr), " "), "Type "+epic+" to pre-approve and confirm")
	if !prompt {
		t.Fatalf("pre-approval had no confirmation prompt: %s", r.stderr)
	}
	for _, want := range []string{task, "Planned work", "Entire result works", "Needs installation", ".fid.toml", "internal/epicrun/**", "no task needs an earlier task installed first", "epic/" + epic, "Starting commit push CI: green", "Sequence 1", "First requirement", "Blocked by " + blockerID, "[routine]", "before landing", "origin/trunk", run.Base.Commit, "example/practice"} {
		if !strings.Contains(preview, want) {
			t.Fatalf("preview missing %q: %s", want, r.stderr)
		}
	}
	assertPreApprovalPermission(t, f, epic, run.ID, "current")
	assertPreApprovalReport(t, f, run, "current")
	before = startEventCount(t, f.workspace)
	if r := runPreApproval(f, runner, "human:mark", epic, epic+"\n", true, true); r.err == nil || !strings.Contains(r.stderr, "open epic run already exists") || strings.Contains(r.stderr, "Type "+epic+" to pre-approve") || startEventCount(t, f.workspace) != before {
		t.Fatalf("second run accepted: %#v", r)
	}
	lifecycleResult(t, f.run("--json", "issue", "ac", "add", task, "--text", "Changed requirements", "--ordinal", "2", "--actor", "human:mark", "--idempotency-key", "criterion"), "issue.ac.add")
	assertPreApprovalPermission(t, f, epic, run.ID, "paused", task+" criteria changed")
	if r := f.run("rebuild"); r.err != nil {
		t.Fatalf("rebuild: %#v", r)
	}
	assertPreApprovalPermission(t, f, epic, run.ID, "paused", task+" criteria changed")
	report := assertPreApprovalReport(t, f, run, "paused")
	reportFact(t, report, "PLAN CHANGES", "", task+" criteria changed", "under pre-approval "+run.ID)
	before = startEventCount(t, f.workspace)
	if refused := f.run("--json", "epic", "withdraw", epic, "--actor", "agent:builder", "--reason", "Stop the run"); refused.err == nil || startEventCount(t, f.workspace) != before {
		t.Fatalf("agent withdrew approval: %#v", refused)
	}
	withdrawn, _ := lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop the run"), "epic.withdraw")
	withdrawal := withdrawn["withdrawal"].(map[string]any)
	if withdrawal["run_id"] != run.ID || withdrawal["actor"] != "human:mark" || withdrawal["reason"] != "Stop the run" || len(withdrawn["merge_attempts"].([]any)) != 0 {
		t.Fatalf("withdrawal receipt = %v", withdrawn)
	}
	assertPreApprovalPermission(t, f, epic, run.ID, "withdrawn")
	if r := f.run("rebuild"); r.err != nil {
		t.Fatalf("rebuild: %#v", r)
	}
	assertPreApprovalPermission(t, f, epic, run.ID, "withdrawn")
	at := withdrawal["at"].(string)
	report = assertPreApprovalReport(t, f, run, "withdrawn")
	reportFact(t, report, "PLAN CHANGES", "", "withdrawn by human:mark", at, "Stop the run")
	withdrawalTime, err := time.Parse(time.RFC3339, at)
	if err != nil {
		t.Fatal(err)
	}
	f.clock = func() time.Time { return withdrawalTime.Add(time.Minute) }
	before = startEventCount(t, f.workspace)
	again := f.run("--json", "epic", "withdraw", epic, "--actor", "human:other", "--reason", "Try again")
	if again.err == nil || !strings.Contains(again.stderr, "pre-approval already withdrawn by human:mark at "+at) || startEventCount(t, f.workspace) != before {
		t.Fatalf("repeat withdrawal: %#v", again)
	}
}

func assertPreApprovalReport(t *testing.T, f *statusFixture, run epicrun.Record, state string) map[string]any {
	t.Helper()
	report, event := lifecycleResult(t, f.run("--json", "epic", "report", run.EpicID), "epic.report")
	if event != nil {
		t.Fatalf("epic report recorded an event: %v", event)
	}
	reportFact(t, report, "PLAN CHANGES", "", "pre-approval "+run.ID+" ("+state+")", run.Actor, run.At, run.Reason)
	reportFact(t, report, "PLAN CHANGES", "", "epic branch "+run.Branch, "starting "+run.Base.Ref+" "+run.Base.Commit, "green push CI recorded")
	reportFact(t, report, "RULES CHANGED", "", "Protected path .fid.toml")
	reportFact(t, report, "RULES CHANGED", "", "Protected path internal/epicrun/**")
	return report
}

func TestPreApprovalRehearsalRefusals(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, scheduling, protected, timing, ci, message string }{
		{"parallel", "prioritised", `[".fid.toml"]`, "", "success", "sequential"},
		{"late-only", "sequential", `[".fid.toml"]`, "Needs real use", "success", "before landing"},
		{"unprotected", "sequential", `["internal/epicrun/**"]`, "", "success", ".fid.toml"},
		{"red", "sequential", `[".fid.toml"]`, "", "failure", "CI is not green"},
		{"moved", "sequential", `[".fid.toml"]`, "", "success", "default branch changed; fetch and preview the plan again"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, epic, _ := preApprovalFixture(t, tt.scheduling, tt.protected, tt.timing)
			before := startEventCount(t, f.workspace)
			runner := preApprovalRunner(t, f, tt.ci)
			r := runPreApproval(f, func(ctx context.Context, args, env []string) github.Result {
				if tt.name == "moved" && strings.Contains(strings.Join(args, " "), "git/ref/heads/") {
					return github.Result{Stdout: []byte(`{"ref":"refs/heads/trunk","object":{"type":"commit","sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}`)}
				}
				return runner(ctx, args, env)
			}, "human:mark", epic, epic+"\n", true, true)
			if r.err == nil || !strings.Contains(r.stderr, tt.message) || startEventCount(t, f.workspace) != before {
				t.Fatalf("pre-approval: %#v", r)
			}
			if strings.Contains(r.stderr, "Starting commit push CI: green") || strings.Contains(r.stderr, "Type "+epic+" to pre-approve") {
				t.Fatalf("refused pre-approval reached confirmation: %s", r.stderr)
			}
		})
	}
}

func preApprovalRunner(t *testing.T, f *statusFixture, conclusion string) github.Runner {
	t.Helper()
	sha := strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/trunk"))
	return func(_ context.Context, args, _ []string) github.Result {
		request := strings.Join(args, " ")
		var response any
		switch {
		case len(args) > 5 && args[0] == "api" && args[5] == "repos/example/practice":
			return practiceDefaultBranch("trunk")
		case strings.Contains(request, "repos/example/practice/git/ref/heads/trunk"):
			response = map[string]any{"ref": "refs/heads/trunk", "object": map[string]any{"type": "commit", "sha": sha}}
		case strings.Contains(request, "repos/example/practice/actions/runs?head_sha="+sha):
			response = map[string]any{"total_count": 1, "runs": []github.WorkflowRun{{ID: 1, Attempt: 1, WorkflowID: 1, Name: "CI", Path: ".github/workflows/ci.yml", Event: "push", HeadSHA: sha, HeadBranch: "trunk", Status: "completed", Conclusion: conclusion, URL: "https://github.com/example/practice/actions/runs/1"}}}
		default:
			t.Fatalf("unexpected GitHub request %s", request)
		}
		data, err := json.Marshal(response)
		return github.Result{Stdout: data, Err: err}
	}
}

func assertPreApprovalPermission(t *testing.T, f *statusFixture, epic, runID, state string, changes ...string) {
	t.Helper()
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	got, err := epicrun.RequireCurrent(q, f.workspace, epic, runID)
	if state == "current" {
		if err != nil || got.ID != runID {
			t.Fatalf("permission denied for current run %s: %+v, %v", runID, got, err)
		}
	} else {
		if err == nil || !strings.Contains(err.Error(), "epic run is "+state) {
			t.Fatalf("permission for %s run %s: %v", state, runID, err)
		}
		for _, change := range changes {
			if !strings.Contains(err.Error(), change) {
				t.Fatalf("permission refusal missing %q: %v", change, err)
			}
		}
	}
	shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	v := shown["pre_approval"].(map[string]any)
	if v["state"] != state || v["run"].(map[string]any)["id"] != runID {
		t.Fatalf("pre-approval = %v; want run %s in state %s", v, runID, state)
	}
	for _, change := range changes {
		if !strings.Contains(fmt.Sprint(v["changes"]), change) {
			t.Fatalf("pre-approval missing %q: %v", change, v)
		}
	}
}

func TestPreApprovalRehearsalPlanChanges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *statusFixture, string, string, string) string
	}{
		{"blocker", func(t *testing.T, f *statusFixture, epic, task, runID string) string {
			created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "New blocker", "--lane", "standard", "--actor", "agent:builder", "--idempotency-key", "blocker"), "issue.create")
			blocker := created["issue"].(map[string]any)["id"].(string)
			linkPlanBlocker(t, f, blocker, task)
			if a := readPlanApproval(t, f, epic); a.State != "current" {
				t.Fatalf("ordinary plan fixture did not allow blocker: %+v", a)
			}
			claimed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--epic", epic, "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
			if claimed["kind"] != "none" || claimed["task"] != nil || claimed["hold"] != nil {
				t.Fatalf("claimed newly added blocker %s while run was paused: %v", blocker, claimed)
			}
			for _, raw := range claimed["queue"].([]any) {
				entry := raw.(map[string]any)
				if entry["id"] == blocker {
					target, ok := entry["target"].(map[string]any)
					if !ok || target["run_id"] != runID || target["branch"] != "epic/"+epic || entry["run_state"] != "paused" {
						t.Fatalf("newly added blocker lost paused run target: %v", entry)
					}
					return blocker + " added to plan"
				}
			}
			t.Fatalf("newly added blocker absent from queue: %v", claimed)
			return ""
		}},
		{"planned lane", func(t *testing.T, f *statusFixture, _, task, _ string) string {
			lifecycleResult(t, f.run("--json", "issue", "update", task, "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "lane"), "issue.update")
			return task + " planned lane changed"
		}},
		{"cancelled task", func(t *testing.T, f *statusFixture, _, task, _ string) string {
			lifecycleResult(t, f.run("--json", "issue", "transition", task, "--to", "cancelled", "--actor", "human:mark", "--reason", "Cancel task", "--idempotency-key", "cancel"), "issue.transition")
			return task + " cancelled"
		}},
		{"brief", func(t *testing.T, f *statusFixture, _, _, _ string) string {
			commitPlanDocument(t, f, "docs/brief.md", "Changed brief\n")
			return "docs/brief.md document changed"
		}},
		{"recipe", func(t *testing.T, f *statusFixture, _, _, _ string) string {
			commitPlanDocument(t, f, "docs/recipe.md", "Changed recipe\n")
			return "docs/recipe.md document changed"
		}},
		{"validation list restored", func(t *testing.T, f *statusFixture, epic, _, _ string) string {
			lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Temporary validation", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "add-temporary"), "epic.validation.add")
			lifecycleResult(t, f.run("--json", "epic", "validation", "remove", epic, "V3", "--actor", "human:mark", "--idempotency-key", "remove-temporary"), "epic.validation.remove")
			return "validation list changed"
		}},
		{"validation timing", func(t *testing.T, f *statusFixture, epic, _, _ string) string {
			lifecycleResult(t, f.run("--json", "epic", "validation", "update", epic, "V1", "--claim", "Entire result works", "--verifier", "review:code", "--after-landing", "Needs installation", "--actor", "human:mark", "--idempotency-key", "timing"), "epic.validation.update")
			return "V1 validation changed"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			commitPlanDocument(t, f, "docs/brief.md", "Original committed brief\n")
			commitPlanDocument(t, f, "docs/recipe.md", "Original committed recipe\n")
			lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", "docs/brief.md", "--actor", "human:mark", "--idempotency-key", "brief"), "issue.update")
			lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Recipe check", "--verifier", "human", "--recipe", "docs/recipe.md", "--actor", "human:mark", "--idempotency-key", "recipe"), "epic.validation.add")
			approveTestEpic(t, f, epic)
			result := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if result.err != nil || !strings.Contains(result.stderr, "Original committed brief") || !strings.Contains(result.stderr, "Original committed recipe") {
				t.Fatalf("pre-approve missing committed documents: %#v", result)
			}
			runID := decodeCanonicalResult(t, result.stdout)["run"].(map[string]any)["id"].(string)
			assertPreApprovalPermission(t, f, epic, runID, "current")
			writeBackupTestFile(t, filepath.Join(f.workspace, "docs/brief.md"), "Local unapproved edit")
			assertPreApprovalPermission(t, f, epic, runID, "current")
			change := tc.change(t, f, epic, task, runID)
			assertPreApprovalPermission(t, f, epic, runID, "paused", change)
			if status := f.run("--json", "status"); status.err != nil || !strings.Contains(status.stdout, "pre-approval is paused") || !strings.Contains(status.stdout, change) {
				t.Fatalf("status did not explain pause: %#v", status)
			}
		})
	}
}

func TestPreApprovalRehearsalAutomaticLaneRaise(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	approveTestEpic(t, f, epic)
	r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if r.err != nil {
		t.Fatalf("pre-approve: %#v", r)
	}
	runID := decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)["id"].(string)
	taken := selectionNext(t, f, "agent:builder")
	hold := taken["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	runGitForTest(t, f.workspace, "checkout", "-b", "lane-raise")
	writeBackupTestFile(t, filepath.Join(f.workspace, "code.go"), "package fixture\n")
	runGitForTest(t, f.workspace, "add", ".")
	runGitForTest(t, f.workspace, "commit", "-m", "Standard change")
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	pr := doneeval.GitHubFacts{PR: &github.PullRequest{
		Number: 1, URL: "https://github.com/example/practice/pull/1", State: "OPEN",
		HeadSHA: strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "HEAD")),
		BaseSHA: strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/trunk")), BaseRef: "epic/" + epic,
	}}
	lifecycleResult(t, runEpicTargetHandoff(t, f, doneRunner(t, pr, nil), "--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--pr", pr.PR.URL, "--idempotency-key", "handoff"), "task.handoff")
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			runFIDCommand(t, f.workspace, "rebuild")
		}
		shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
		if shown["issue"].(map[string]any)["lane"] != "standard" {
			t.Fatalf("expected lane raise: %v", shown)
		}
		assertPreApprovalPermission(t, f, epic, runID, "current")
	}
}

func TestPreApprovalRehearsalRechecksAfterConfirmation(t *testing.T) {
	t.Parallel()
	for _, tt := range []string{"plan", "CI", "second run", "default tip", "protected paths", "local tip"} {
		t.Run(tt, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			green := preApprovalRunner(t, f, "success")
			red := preApprovalRunner(t, f, "failure")
			confirmed := false
			other, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Other run", "--scheduling", "sequential", "--actor", "human:mark", "--idempotency-key", "other"), "issue.create")
			otherID := other["issue"].(map[string]any)["id"].(string)
			lifecycleResult(t, f.run("--json", "epic", "validation", "add", otherID, "--claim", "Other passes", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "other-validation"), "epic.validation.add")
			o := epicwork.PreApprovalOptions{Options: epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Reviewed", Clock: time.Now}, Runner: func(ctx context.Context, args, env []string) github.Result {
				if confirmed && tt == "CI" {
					return red(ctx, args, env)
				}
				if confirmed && tt == "default tip" && strings.Contains(strings.Join(args, " "), "git/ref/heads/") {
					return github.Result{Stdout: []byte(`{"ref":"refs/heads/trunk","object":{"type":"commit","sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}`)}
				}
				return green(ctx, args, env)
			}, ConfirmRun: func(epicwork.PreApprovalPreview) (bool, error) {
				switch tt {
				case "plan":
					addPlanCriterion(t, f, task, "Changed during prompt", 1)
				case "protected paths":
					commit := changePreApprovalPaths(t, f, `[".fid.toml"]`, `[".fid.toml", "internal/epicrun/**"]`)
					identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", commit)
				case "local tip":
					commitPlanDocument(t, f, "unrelated.txt", "A new local default tip\n")
				case "second run":
					if got := runPreApproval(f, green, "human:mark", otherID, otherID+"\n", true, true); got.err != nil {
						t.Fatalf("second run during prompt: %#v", got)
					}
				}
				confirmed = true
				return true, nil
			}}
			want := map[string]string{
				"plan":            "epic plan changed after preview",
				"CI":              "CI is not green",
				"second run":      "open epic run already exists",
				"default tip":     "default branch changed",
				"protected paths": "epic plan changed after preview",
				"local tip":       "epic plan changed after preview",
			}[tt]
			before := startEventCount(t, f.workspace)
			if _, err := epicwork.PreApprove(t.Context(), o); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("pre-approval after confirmation = %v; want %q", err, want)
			}
			after := startEventCount(t, f.workspace)
			if tt == "plan" || tt == "second run" {
				before++
			}
			if after != before {
				t.Fatalf("unexpected journal events after refusal: %d, want %d", after, before)
			}
			shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
			if shown["pre_approval"] != nil || !confirmed {
				t.Fatalf("refused pre-approval changed run: %v", shown)
			}
		})
	}
}
