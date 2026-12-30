//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestFirstLoopConventionalPRTitle(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, commits, subject string
		noBrief                bool
	}{
		{"first-feat", "    subprocess.run(['git', 'commit', '--allow-empty', '-qm', 'feat(loop)!: readable reviews'], check=True)\n" +
			"    subprocess.run(['git', 'commit', '--allow-empty', '-qm', 'feat: later feature'], check=True)\n", "feat(loop)!: readable reviews", false},
		{"no-feat", "    subprocess.run(['git', 'commit', '--allow-empty', '-qm', 'fix: later repair'], check=True)\n", "test: stub implementation", false},
		{"no-brief", "", "test: stub implementation", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			scenario := "approve"
			if tt.noBrief {
				scenario = "no-brief"
			}
			j := newFirstLoop(t, scenario)
			stem := "test"
			if tt.noBrief {
				stem = j.task
			}
			if tt.commits != "" {
				firstLoopReplaceStub(t, j, "agent", `    Path(os.environ["LOOP_REPORT"]).write_text`, tt.commits+`    Path(os.environ["LOOP_REPORT"]).write_text`)
			}
			j.run(t, 0)
			var title string
			for _, call := range j.calls(t) {
				if call["kind"] == "create" {
					title = call["title"].(string)
				}
			}
			if want := tt.subject + " (RESET " + stem + ")"; title != want {
				t.Fatalf("PR title = %q, want %q", title, want)
			}
		})
	}
}

func TestFirstLoopBranchDropsBriefStem(t *testing.T) {
	t.Parallel()
	j := newFirstLoop(t, "approve")
	p22Write(t, j.root, "docs/briefs/2.6.md", "Approved numeric brief.\n")
	closureRun(t, j.root, "git", "add", ".")
	closureRun(t, j.root, "git", "commit", "-qm", "Numeric brief")
	closureRun(t, j.root, "git", "push", "-q", "origin", "HEAD:trunk")
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	w.call("issue", "update", j.task, "--title", "2.6 Usage capture", "--spec-md", "docs/briefs/2.6.md", "--actor", "human:planner", "--idempotency-key", "numeric-title")
	j.run(t, 0)
	branch, _ := closureRun(t, j.root, "git", "branch", "--show-current")
	if strings.TrimSpace(branch) != "reset-2.6-usage-capture" {
		t.Fatalf("task branch repeats brief stem: %s", branch)
	}
}

func TestFirstLoopFindingAnswers(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"delivered", "restart", "pending"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, "answers", true)
			w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
			approval := p21Path(t, w.call("show", j.epic), "result", "epic_approval").(map[string]any)
			if approval["state"] != "current" || approval["decision_id"] == nil {
				t.Fatalf("source epic must have a current approval before building: %v", approval)
			}
			switch scenario {
			case "restart":
				firstLoopReplaceStub(t, j, "gh", `if Path(sys.argv[0]).name == "gh":`, `if Path(sys.argv[0]).name == "gh":
    if args[:2] == ["pr", "edit"] and not (state / "edit-failed").exists():
        (state / "edit-failed").touch()
        print("temporary edit failure after answers", file=sys.stderr)
        sys.exit(1)`)
				if out := j.run(t, 1); !strings.Contains(out, "temporary edit failure after answers") {
					t.Fatal(out)
				}
			case "pending":
				firstLoopReplaceStub(t, j, "gh", `        log(kind="comment",`, `        if "## Review:" not in Path(args[args.index("--body-file") + 1]).read_text():
            print("offline answer delivery", file=sys.stderr)
            sys.exit(1)
        log(kind="comment",`)
			}
			out := j.run(t, 0)
			if scenario == "pending" && !strings.Contains(out, "review-post-pending") {
				t.Fatalf("pending response delivery was not printed: %s", out)
			}
			current := p21Path(t, w.call("show", j.epic), "result", "epic_approval").(map[string]any)
			if current["state"] != "current" || current["decision_id"] != approval["decision_id"] {
				t.Fatalf("deferral changed the source epic's approval: %v -> %v", approval, current)
			}
			firstLoopAssertAnswers(t, j, scenario != "pending")
		})
	}
}

func TestFirstLoopSameEpicDeferralRefused(t *testing.T) {
	t.Parallel()
	j := newFirstLoop(t, "answers", true)
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	approval := p21Path(t, w.call("show", j.epic), "result", "epic_approval").(map[string]any)
	if approval["state"] != "current" || approval["decision_id"] == nil {
		t.Fatalf("source epic must have a current approval before building: %v", approval)
	}
	j.env = append(j.env, "LOOP_BACKLOG_EPIC="+j.epic)
	if out := j.run(t, 1); !strings.Contains(out, "LOOP_BACKLOG_EPIC") || !strings.Contains(out, j.epic) {
		t.Fatalf("same-epic refusal must name the backlog setting and epic: %s", out)
	}
	current := p21Path(t, w.call("show", j.epic), "result", "epic_approval").(map[string]any)
	if current["state"] != "current" || current["decision_id"] != approval["decision_id"] {
		t.Fatalf("refusal changed the source epic's approval: %v -> %v", approval, current)
	}
	rounds := p21Path(t, w.call("review", "list", j.task), "result", "rounds").([]any)
	if len(rounds) != 1 {
		t.Fatalf("refusal reached another review: %v", rounds)
	}
	for _, finding := range rounds[0].(map[string]any)["findings"].([]any) {
		if finding.(map[string]any)["responses"] != nil {
			t.Fatalf("refusal recorded a partial response: %v", finding)
		}
	}
	tasks := p21Path(t, w.call("issue", "list", "--kind", "task"), "result", "issues").([]any)
	if len(tasks) != 1 || tasks[0].(map[string]any)["id"] != j.task {
		t.Fatalf("refusal created a task: %v", tasks)
	}
}

func TestFirstLoopMoveBetweenFindingResponses(t *testing.T) {
	t.Parallel()
	j := newFirstLoop(t, "answers", true)
	// Move and approve after the first answer has been recorded, while its
	// PR comment is being delivered and before the loop can write the deferral.
	firstLoopReplaceStub(t, j, "gh", `        log(kind="comment",`, `        if not (state / "moved-approval").exists() and "## Finding answer:" in Path(args[args.index("--body-file") + 1]).read_text():
            import pty
            task = os.environ["FIRST_LOOP_TASK"]
            backlog = os.environ["LOOP_BACKLOG_EPIC"]
            fid("issue", "move", task, "--epic", backlog, "--actor", "human:mark",
                "--reason", "Regroup work", "--idempotency-key", "move-between-answers")
            master, slave = pty.openpty()
            try:
                os.write(master, (backlog + "\n").encode())
                subprocess.run([os.environ["LOOP_FID"], "--json", "epic", "approve", backlog,
                                "--actor", "human:mark", "--reason", "Approve moved work",
                                "--idempotency-key", "approve-moved-work"],
                               stdin=slave, stderr=slave, stdout=subprocess.PIPE, check=True, timeout=10)
            finally:
                os.close(slave)
                os.close(master)
            approval = fid("show", backlog)["epic_approval"]
            assert approval["state"] == "current", approval
            (state / "moved-approval").write_text(approval["decision_id"])
        log(kind="comment",`)
	firstLoopAssertMovedDeferralRefused(t, j, j.run(t, 1))
}

func TestFirstLoopDeferralRetry(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"move", "unchanged"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, "answers", true)
			w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
			approval := p21Path(t, w.call("show", j.epic), "result", "epic_approval").(map[string]any)
			if approval["state"] != "current" {
				t.Fatalf("source approval must be current: %v", approval)
			}
			script := filepath.Join(j.state, "deferral-retry.py")
			if err := os.WriteFile(script, readP21File(t, "testdata/first-loop-deferral-retry.py"), 0o600); err != nil {
				t.Fatal(err)
			}
			j.env = append(j.env, "FIRST_LOOP_SCRIPT="+filepath.Join(integrationRepositoryRoot(), "loops/loop.py"),
				"FIRST_LOOP_RETRY_MOVE="+scenario)
			want := 0
			if scenario == "move" {
				want = 1
			}
			out := j.runScript(t, want, script)
			if !strings.Contains(out, "lock-unavailable; retrying in 1s") {
				t.Fatalf("retryable refusal did not start backoff: %s", out)
			}
			if _, err := os.Stat(filepath.Join(j.state, "deferral-backoff")); err != nil {
				t.Fatalf("deferral retry did not enter backoff: %v", err)
			}
			if scenario == "move" {
				firstLoopAssertMovedDeferralRefused(t, j, out)
				return
			}
			firstLoopAssertAnswers(t, j, true)
			current := p21Path(t, w.call("show", j.epic), "result", "epic_approval").(map[string]any)
			if current["state"] != "current" || current["decision_id"] != approval["decision_id"] {
				t.Fatalf("retry changed the source approval: %v -> %v", approval, current)
			}
		})
	}
}

func firstLoopAssertMovedDeferralRefused(t *testing.T, j firstLoop, out string) {
	t.Helper()
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	if !strings.Contains(out, "LOOP_BACKLOG_EPIC is the reviewed task's epic "+j.backlog) {
		t.Fatalf("missing same-epic refusal after move: %s", out)
	}
	approval := string(readP21File(t, filepath.Join(j.state, "moved-approval")))
	if issue := p21Path(t, w.call("show", j.task), "result", "issue").(map[string]any); issue["parent_id"] != j.backlog {
		t.Fatalf("task was not moved to the backlog: %v", issue)
	}
	current := p21Path(t, w.call("show", j.backlog), "result", "epic_approval").(map[string]any)
	if current["state"] != "current" || current["decision_id"] != approval {
		t.Fatalf("deferral refusal changed the renewed approval %s: %v", approval, current)
	}
	rounds := p21Path(t, w.call("review", "list", j.task), "result", "rounds").([]any)
	if len(rounds) != 1 {
		t.Fatalf("refusal reached another review: %v", rounds)
	}
	for _, raw := range rounds[0].(map[string]any)["findings"].([]any) {
		finding := raw.(map[string]any)
		if finding["severity"] == "major" {
			responses, ok := finding["responses"].([]any)
			if !ok || len(responses) != 1 || responses[0].(map[string]any)["actor"] != w.actor {
				t.Fatalf("the earlier answer was lost: %v", finding)
			}
		} else if finding["responses"] != nil || finding["open"] != true {
			t.Fatalf("refused deferral was recorded: %v", finding)
		}
	}
	tasks := p21Path(t, w.call("issue", "list", "--kind", "task"), "result", "issues").([]any)
	if len(tasks) != 1 || tasks[0].(map[string]any)["id"] != j.task {
		t.Fatalf("refusal created a task: %v", tasks)
	}

	// A retry with a different backlog completes the pending deferral and
	// skips the recorded answer, leaving the moved task's approval current.
	destination := j.backlog
	j.backlog = j.epic
	j.env = append(j.env, "LOOP_BACKLOG_EPIC="+j.backlog)
	j.run(t, 0)
	firstLoopAssertAnswers(t, j, true)
	current = p21Path(t, w.call("show", destination), "result", "epic_approval").(map[string]any)
	if current["state"] != "current" || current["decision_id"] != approval {
		t.Fatalf("retry changed the renewed approval %s: %v", approval, current)
	}
}

func TestFirstLoopPartialFindingAnswersRestart(t *testing.T) {
	t.Parallel()
	for _, first := range []string{"answer", "defer"} {
		t.Run(first+"-first", func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, "answers")
			second := "defer"
			if first == "defer" {
				second = "answer"
				firstLoopReplaceStub(t, j, "agent", `write_text(json.dumps(answers))`, `write_text(json.dumps(list(reversed(answers))))`)
			}
			wrapper := filepath.Join(j.state, "bin", "fid-wrapper")
			script := `#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
args = sys.argv[1:]
failed = Path(os.environ["FIRST_LOOP_STATE"]) / "response-refused"
if args[:3] == ["--json", "finding", os.environ["FIRST_LOOP_REFUSE"]] and not failed.exists():
    failed.touch()
    print(json.dumps({"contract_version": "fid-cli.v2", "ok": False,
                      "operation": "finding." + args[2],
                      "error": {"code": "invalid-argument", "retryable": False}}), file=sys.stderr)
    sys.exit(2)
binary = os.environ["FIRST_LOOP_REAL_FID"]
os.execv(binary, [binary, *args])
`
			if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			j.env = append(j.env, "LOOP_FID="+wrapper, "FIRST_LOOP_REAL_FID="+j.binary, "FIRST_LOOP_REFUSE="+second)
			if out := j.run(t, 1); !strings.Contains(out, "invalid-argument") {
				t.Fatalf("response refusal did not stop the loop: %s", out)
			}
			w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
			rounds := p21Path(t, w.call("review", "list", j.task), "result", "rounds").([]any)
			if len(rounds) != 1 {
				t.Fatalf("refusal reached another review: %v", rounds)
			}
			var recorded int
			for _, raw := range rounds[0].(map[string]any)["findings"].([]any) {
				if responses, ok := raw.(map[string]any)["responses"].([]any); ok {
					recorded += len(responses)
				}
			}
			if recorded != 1 {
				t.Fatalf("responses before restart = %d, want one", recorded)
			}
			j.run(t, 0)
			firstLoopAssertAnswers(t, j, true)
		})
	}
}

func firstLoopAssertAnswers(t *testing.T, j firstLoop, delivered bool) {
	t.Helper()
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	rounds := p21Path(t, w.call("review", "list", j.task), "result", "rounds").([]any)
	findings := rounds[0].(map[string]any)["findings"].([]any)
	if len(rounds) != 3 || rounds[2].(map[string]any)["stream"] != "judge" || rounds[2].(map[string]any)["sealed"] != true || len(findings) != 2 {
		t.Fatalf("expected CHANGES, APPROVE and a sealed judge with two findings: %v", rounds)
	}
	for _, raw := range findings {
		finding := raw.(map[string]any)
		responses, ok := finding["responses"].([]any)
		if !ok || len(responses) != 1 || responses[0].(map[string]any)["actor"] != w.actor {
			t.Fatalf("finding lacks exactly one builder response: %v", finding)
		}
		response := responses[0].(map[string]any)
		if finding["severity"] == "major" && !strings.Contains(response["text"].(string), "`change_test.go`") {
			t.Fatalf("answer lost Markdown: %v", response)
		}
		if finding["severity"] == "minor" {
			deferred := response["deferred_task"].(map[string]any)
			if deferred["title"] != "Document the retry example" || deferred["epic_id"] != j.backlog ||
				response["finding_id"] != finding["id"] {
				t.Fatalf("deferral receipt lost destination or finding: %v", response)
			}
			id := deferred["id"].(string)
			shown := w.call("show", id)
			issue := p21Path(t, shown, "result", "issue").(map[string]any)
			if issue["status"] != "todo" || issue["parent_id"] != j.backlog {
				t.Fatalf("deferral did not create work awaiting acceptance in the backlog: %v", issue)
			}
			criteria := issue["acceptance_criteria"].([]any)
			if len(criteria) != 1 || !strings.Contains(criteria[0].(map[string]any)["text"].(string), "Address "+finding["id"].(string)+": Retry explanation") {
				t.Fatalf("discovery criterion lost the original finding: %v", criteria)
			}
			linked := false
			for _, value := range p21Path(t, w.call("link", "list", id, "--type", "issue"), "result", "links").([]any) {
				link := value.(map[string]any)
				if link["relation"] == "discovered_from" && link["direction"] == "outgoing" && link["entity_id"] == j.task {
					linked = true
				}
			}
			if !linked {
				t.Fatalf("deferred task %s has no discovery link to %s", id, j.task)
			}
			loopQueueReason(t, w.call("next", "--explain"), id, "not-accepted")
		}
		var posts int
		var bodies []string
		for _, call := range j.calls(t) {
			if call["kind"] == "comment" && (strings.Contains(call["body"].(string), "## Finding answer:") || strings.Contains(call["body"].(string), "## Deferred finding:")) && strings.Contains(call["body"].(string), finding["id"].(string)) {
				posts++
				bodies = append(bodies, call["body"].(string))
			}
		}
		want := 0
		if delivered {
			want = 1
		}
		if posts != want {
			t.Fatalf("response comments for %s = %d, want %d: %v", finding["id"], posts, want, bodies)
		}
	}
}

func TestFirstLoopMalformedAnswers(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, expression string }{
		{"json", strconv.Quote("{bad-json")},
		{"object", strconv.Quote(`{}`)},
		{"entry", strconv.Quote(`[{}]`)},
		{"unknown", strconv.Quote(`[{"finding_id":"unknown","answer":"Fixed"}]`)},
		{"partial-invalid", `json.dumps(answers + [{}])`},
		{"duplicate", `json.dumps([answers[0], answers[0]])`},
		{"both", `json.dumps([dict(answers[0], defer="Later")])`},
		{"blank", `json.dumps([dict(answers[0], answer=" ")])`},
		{"major-defer", `json.dumps([{"finding_id":answers[0]["finding_id"],"defer":"Later"}])`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, "answers")
			firstLoopReplaceStub(t, j, "agent", `write_text(json.dumps(answers))`, `write_text(`+tt.expression+`)`)
			if out := j.run(t, 1); !strings.Contains(out, "answers") {
				t.Fatalf("missing answers diagnostic: %s", out)
			}
			for _, call := range j.calls(t) {
				if call["kind"] == "edit" || call["kind"] == "ready" {
					t.Fatalf("malformed answers reached hand-off: %v", call)
				}
			}
			w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
			for _, round := range p21Path(t, w.call("review", "list", j.task), "result", "rounds").([]any) {
				for _, finding := range round.(map[string]any)["findings"].([]any) {
					if finding.(map[string]any)["responses"] != nil {
						t.Fatalf("malformed file recorded partial responses: %v", finding)
					}
				}
			}
		})
	}
}

func TestLoopFindingResponseContract(t *testing.T) {
	t.Parallel()
	j := newFirstLoop(t, "answers")
	// Stop after the first recorded CHANGES round, before a fixer can answer it.
	firstLoopReplaceStub(t, j, "agent", `    merging = subprocess.run`, `    if context["reviews"]["rounds"]:
        sys.exit(42)
    merging = subprocess.run`)
	j.run(t, 1)
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	rounds := p21Path(t, w.call("review", "list", j.task), "result", "rounds").([]any)
	findings := rounds[0].(map[string]any)["findings"].([]any)
	c := &loopContract{t: t, decl: readLoopDeclaration(t)}
	for i, verb := range []string{"answer", "defer"} {
		flag := "--text"
		if verb == "defer" {
			flag = "--title"
		}
		id := findings[i].(map[string]any)["id"].(string)
		c.observe("finding-"+verb, w.call("finding", verb, id, "--actor", w.actor, flag, "Follow up the retry"), 0)
	}
	c.observe("review-list-responses", w.call("review", "list", j.task), 0)
	c.observe("status-pending-responses", w.call("status"), 0)
}
