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
	return commandExecutionResult{stdout: out.String(), stderr: errout.String(), err: err}
}

// The rehearsal tag deliberately drives the actual command and journal with a
// local fixture and an injected GitHub reader. It never contacts GitHub.
func TestPreApprovalRehearsalLifecycle(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml", "internal/epicrun/**"]`, "")
	runner := preApprovalRunner(t, f, "success")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Installed usage", "--verifier", "review:code", "--after-landing", "Needs installation", "--actor", "human:mark", "--idempotency-key", "later"), "epic.validation.add")
	before := startEventCount(t, f.workspace)
	for _, tt := range []struct {
		actor   string
		in, err bool
	}{{"agent:builder", true, true}, {"human:mark", false, true}, {"human:mark", true, false}} {
		r := runPreApproval(f, runner, tt.actor, epic, epic+"\n", tt.in, tt.err)
		if r.err == nil || startEventCount(t, f.workspace) != before {
			t.Fatalf("unauthorized pre-approval: %#v", r)
		}
	}
	for _, answer := range []string{"", "no\n", epic} {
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
	if run := receipt.Result.Run; run.Branch != "epic/"+epic || run.Base.Commit != strings.TrimSpace(identityGit(t, f.workspace, "rev-parse", "refs/remotes/origin/trunk")) || run.Actor != "human:mark" || !run.InstallIndependent || len(run.CI) != 1 {
		t.Fatalf("run receipt = %+v", run)
	}
	for _, want := range []string{task, "Planned work", "Entire result works", "Needs installation", ".fid.toml", "internal/epicrun/**", "installed", "epic/" + epic} {
		if !strings.Contains(strings.Join(strings.Fields(r.stderr), " "), want) {
			t.Fatalf("preview missing %q: %s", want, r.stderr)
		}
	}
	assertState := func(state string, changes ...string) {
		t.Helper()
		r, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
		p := r["pre_approval"].(map[string]any)
		if p["state"] != state {
			t.Fatalf("pre-approval = %v; want %s", p, state)
		}
		for _, change := range changes {
			if !strings.Contains(fmt.Sprint(p["changes"]), change) {
				t.Fatalf("pre-approval = %v, missing %s", p, change)
			}
		}
	}
	assertState("current")
	if r := runPreApproval(f, runner, "human:mark", epic, epic+"\n", true, true); r.err == nil {
		t.Fatalf("second run accepted: %#v", r)
	}
	lifecycleResult(t, f.run("--json", "issue", "ac", "add", task, "--text", "Changed requirements", "--ordinal", "1", "--actor", "human:mark", "--idempotency-key", "criterion"), "issue.ac.add")
	assertState("paused", task+" criteria changed")
	if r := f.run("rebuild"); r.err != nil {
		t.Fatalf("rebuild: %#v", r)
	}
	assertState("paused", task+" criteria changed")
	before = startEventCount(t, f.workspace)
	if refused := f.run("--json", "epic", "withdraw", epic, "--actor", "agent:builder", "--reason", "Stop the run"); refused.err == nil || startEventCount(t, f.workspace) != before {
		t.Fatalf("agent withdrew approval: %#v", refused)
	}
	withdrawn, _ := lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop the run"), "epic.withdraw")
	if withdrawn["withdrawal"].(map[string]any)["run_id"] != receipt.Result.Run.ID || len(withdrawn["merge_attempts"].([]any)) != 0 {
		t.Fatalf("withdrawal receipt = %v", withdrawn)
	}
	assertPreApprovalPermission(t, f, epic, "withdrawn")
	assertState("withdrawn")
	if r := f.run("rebuild"); r.err != nil {
		t.Fatalf("rebuild: %#v", r)
	}
	assertState("withdrawn")
}

func TestPreApprovalRehearsalRefusals(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, scheduling, protected, timing, ci, message string }{
		{"parallel", "prioritised", `[".fid.toml"]`, "", "success", "sequential"},
		{"late-only", "sequential", `[".fid.toml"]`, "Needs real use", "success", "before landing"},
		{"unprotected", "sequential", `["internal/epicrun/**"]`, "", "success", ".fid.toml"},
		{"red", "sequential", `[".fid.toml"]`, "", "failure", "CI is not green"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, epic, _ := preApprovalFixture(t, tt.scheduling, tt.protected, tt.timing)
			before := startEventCount(t, f.workspace)
			r := runPreApproval(f, preApprovalRunner(t, f, tt.ci), "human:mark", epic, epic+"\n", true, true)
			if r.err == nil || !strings.Contains(r.stderr, tt.message) || startEventCount(t, f.workspace) != before {
				t.Fatalf("pre-approval: %#v", r)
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

func assertPreApprovalPermission(t *testing.T, f *statusFixture, epic, state string, changes ...string) {
	t.Helper()
	shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	v := shown["pre_approval"].(map[string]any)
	if v["state"] != state {
		t.Fatalf("pre-approval state=%v want %s", v, state)
	}
	for _, change := range changes {
		if !strings.Contains(fmt.Sprint(v["changes"]), change) {
			t.Fatalf("pre-approval missing %q: %v", change, v)
		}
	}
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	_, err = epicrun.RequireCurrent(q, f.workspace, epic, v["run"].(map[string]any)["id"].(string))
	if (err == nil) != (state == "current") {
		t.Fatalf("permission with state %s: %v", state, err)
	}
}

func TestPreApprovalRehearsalPlanChanges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *statusFixture, string, string) string
	}{
		{"blocker", func(t *testing.T, f *statusFixture, epic, task string) string {
			created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "New blocker", "--lane", "standard", "--actor", "agent:builder", "--idempotency-key", "blocker"), "issue.create")
			blocker := created["issue"].(map[string]any)["id"].(string)
			linkPlanBlocker(t, f, blocker, task)
			if a := readPlanApproval(t, f, epic); a.State != "current" {
				t.Fatalf("ordinary plan fixture did not allow blocker: %+v", a)
			}
			return blocker + " added to plan"
		}},
		{"planned lane", func(t *testing.T, f *statusFixture, _, task string) string {
			lifecycleResult(t, f.run("--json", "issue", "update", task, "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "lane"), "issue.update")
			return task + " planned lane changed"
		}},
		{"cancelled task", func(t *testing.T, f *statusFixture, _, task string) string {
			lifecycleResult(t, f.run("--json", "issue", "transition", task, "--to", "cancelled", "--actor", "human:mark", "--reason", "Cancel task", "--idempotency-key", "cancel"), "issue.transition")
			return task + " cancelled"
		}},
		{"brief", func(t *testing.T, f *statusFixture, _, _ string) string {
			commitPlanDocument(t, f, "docs/brief.md", "Changed brief\n")
			return "docs/brief.md document changed"
		}},
		{"recipe", func(t *testing.T, f *statusFixture, _, _ string) string {
			commitPlanDocument(t, f, "docs/recipe.md", "Changed recipe\n")
			return "docs/recipe.md document changed"
		}},
		{"validation timing", func(t *testing.T, f *statusFixture, epic, _ string) string {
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
			assertPreApprovalPermission(t, f, epic, "current")
			writeBackupTestFile(t, filepath.Join(f.workspace, "docs/brief.md"), "Local unapproved edit")
			assertPreApprovalPermission(t, f, epic, "current")
			change := tc.change(t, f, epic, task)
			assertPreApprovalPermission(t, f, epic, "paused", change)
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
	if r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true); r.err != nil {
		t.Fatalf("pre-approve: %#v", r)
	}
	taken := selectionNext(t, f, "agent:builder")
	hold := taken["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	runGitForTest(t, f.workspace, "checkout", "-b", "lane-raise")
	writeBackupTestFile(t, filepath.Join(f.workspace, "code.go"), "package fixture\n")
	runGitForTest(t, f.workspace, "add", ".")
	runGitForTest(t, f.workspace, "commit", "-m", "Standard change")
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	lifecycleResult(t, f.run("--json", "handoff", "--hold", hold, "--actor", "agent:builder", "--pr", "https://github.com/example/practice/pull/1", "--idempotency-key", "handoff"), "task.handoff")
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			runFIDCommand(t, f.workspace, "rebuild")
		}
		shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
		if shown["issue"].(map[string]any)["lane"] != "standard" {
			t.Fatalf("expected lane raise: %v", shown)
		}
		assertPreApprovalPermission(t, f, epic, "current")
	}
}

func TestPreApprovalRehearsalRechecksAfterConfirmation(t *testing.T) {
	t.Parallel()
	for _, tt := range []string{"plan", "CI", "second run", "default tip"} {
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
				case "second run":
					if got := runPreApproval(f, green, "human:mark", otherID, otherID+"\n", true, true); got.err != nil {
						t.Fatalf("second run during prompt: %#v", got)
					}
				}
				confirmed = true
				return true, nil
			}}
			if _, err := epicwork.PreApprove(t.Context(), o); err == nil {
				t.Fatal("pre-approval recorded stale preview")
			}
			shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
			if shown["pre_approval"] != nil || !confirmed {
				t.Fatalf("refused pre-approval changed run: %v", shown)
			}
		})
	}
}
