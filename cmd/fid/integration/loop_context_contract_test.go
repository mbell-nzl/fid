//go:build integration

package integration

import (
	"os"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestLoopMergeReadinessContract(t *testing.T) {
	t.Parallel()
	c := &loopContract{t: t, decl: readLoopDeclaration(t)}
	root, binary := gittest.NewWorkspace(t), integrationFIDBinary(t)
	p21Run(t, binary, root, "init", "--prefix", "FID", "--json")
	p22Write(t, root, ".fid.toml", "[lanes.standard]\nchecks=[]\nauto_merge=true\n[review]\ntest_adequacy=[]\n[merge]\nrequired_github_checks=['quality']\n")
	closureRun(t, root, "git", "add", ".fid.toml")
	closureRun(t, root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Trusted merge policy")
	closureRun(t, root, "git", "remote", "add", "origin", "/no/such/offline-origin")
	closureRun(t, root, "git", "update-ref", "refs/remotes/origin/trunk", "HEAD")
	closureRun(t, root, "git", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	w := loopWorker{t, binary, root, "agent:builder"}
	task := w.create("task", "Delegated merge", "")
	handoff := w.build("", task, "merge-readiness")
	c.observe("show-merge-missing", w.call("show", task), 0)
	reviewer := loopWorker{t, binary, gittest.AddWorktree(t, root), "agent:reviewer"}
	loopRound(reviewer, task, "APPROVE", "merge-approved", []string{"code"})
	in := map[string]any{"reviewer": map[string]any{"actor": "agent:judge", "model": "openai/gpt-6.1-sol", "session_id": "merge-judge"}, "stream": "judge", "profiles": []string{"merge"}, "verdict": "MERGE", "reason": "Evidence supports merging", "purpose": "Judge the merge", "verification": "Reviews checked", "findings": []any{}}
	input := p21Input(t, t.TempDir(), "judge", in)
	w.call("review", "record", task, "--input", input, "--actor", "agent:judge", "--idempotency-key", "merge-judge")
	shown := w.call("show", task)
	c.observe("show-merge-ready", shown, 0)
	if p21Path(t, shown, "result", "merge_readiness", "ready") != true || p21PathString(t, shown, "result", "merge_readiness", "head") != p21PathString(t, handoff, "result", "head") {
		t.Fatalf("merge readiness does not permit the hand-off head: %v", shown)
	}
	status := w.call("status")
	if !strings.Contains(string(p21JSON(t, status)), `"kind": "merge"`) {
		t.Fatalf("ready task not listed for merge: %v", status)
	}

	intent := w.call("merge", "record", task, "--handoff", p21PathString(t, handoff, "result", "handoff_id"), "--head", p21PathString(t, handoff, "result", "head"), "--actor", "agent:loop", "--attempt", "attempt")
	for _, path := range c.decl.Fields["merge.record"] {
		loopField(t, intent["result"], strings.Split(path, "."))
	}
	if p21PathString(t, intent, "operation") != "merge.record" || p21PathString(t, intent, "result", "actor") != "agent:loop" || p21PathString(t, intent, "result", "head") != p21PathString(t, handoff, "result", "head") {
		t.Fatalf("intent attribution=%v", intent)
	}
	ending := w.call("merge", "finish", p21PathString(t, intent, "result", "id"), "--outcome", "unknown", "--actor", "agent:loop")
	for _, path := range c.decl.Fields["merge.finish"] {
		loopField(t, ending["result"], strings.Split(path, "."))
	}

}

func TestLoopContextContract(t *testing.T) {
	t.Parallel()
	c := &loopContract{t: t, decl: readLoopDeclaration(t)}
	root, binary := handoffJourneyRepo(t, true)
	w := loopWorker{t, binary, root, "agent:builder"}
	task := w.create("task", "Build from the approved brief", "", "--spec-md", "docs/briefs/2.5.md")
	w.call("issue", "ac", "add", task, "--ordinal", "1", "--text", "The first loop runs", "--actor", "human:planner", "--idempotency-key", "criterion")
	c.observe("show-brief", w.call("show", task), 0)
	c.observe("review-list-empty", w.call("review", "list", task), 0)
	w.build("", task, "context")
	c.observe("show-handed-off", w.call("show", task), 0)
	c.observe("status-review-due", w.call("status"), 0)
	reviewer := loopWorker{t, binary, gittest.AddWorktree(t, root), "agent:reviewer"}
	reviewer.wantNext("", true, "review", task)
	round := loopRound(reviewer, task, "CHANGES", "context-changes", []string{"code"})
	c.observe("review-list-changes", w.call("review", "list", task), 0)
	c.observe("status-changes", w.call("status"), 0)
	finding := p21Path(t, round, "result", "round", "findings").([]any)[0].(map[string]any)["id"].(string)
	w.call("finding", "answer", finding, "--text", "Fixed with a retry regression", "--actor", w.actor)
	taken := w.wantNext("", true, "rework", task)
	hold := p21PathString(t, taken, "result", "hold", "id")
	loopCommit(t, root, "Fix context finding")
	c.observe("show-stale-check", w.call("show", task), 0)
	w.call("check", "--hold", hold, "--actor", w.actor, "--idempotency-key", "fixed-context-check")
	w.call("handoff", "--hold", hold, "--actor", w.actor, "--pr", "https://github.com/mbell-nzl/fid/pull/63", "--idempotency-key", "fixed-context-handoff")
	reviewer.wantNext("", true, "review", task)
	loopRound(reviewer, task, "APPROVE", "context-approve", []string{"code"}, finding)
	c.observe("review-list-resolved", w.call("review", "list", task), 0)
	c.observe("status-approved", w.call("status"), 0)
	nullable := w.create("task", "Task with no brief or criteria", "")
	c.observe("show-no-brief", w.call("show", nullable), 0)
}

func TestLoopReadinessContract(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"routine", "assured"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			c := &loopContract{t: t, decl: readLoopDeclaration(t)}
			j := newFirstLoop(t, scenario)
			w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
			if scenario == "routine" {
				firstLoopRoutine(t, j)
			} else {
				firstLoopReplaceStub(t, j, "agent", `if work["kind"] == "review":`, `if work["kind"] == "review":
    if work["review"]["stream"] == "separate" and not (state / "separate-interrupted").exists():
        (state / "separate-interrupted").touch()
        sys.exit(42)`)
				j.run(t, 1)
				c.observe("status-primary-only", w.call("status"), 0)
				for _, call := range j.calls(t) {
					if call["kind"] == "ready" {
						t.Fatal("PR became ready before its required separate review")
					}
				}
			}
			j.run(t, 0)
			c.observe("status-"+scenario, w.call("status"), 0)
		})
	}
}

func TestLoopBackupContract(t *testing.T) {
	t.Parallel()
	c := &loopContract{t: t, decl: readLoopDeclaration(t)}
	j := newBackupJourney(t)
	for _, outcome := range []string{"pushed", "unchanged"} {
		run := backupJourneyFID(t, j.env, j.workspace, "--json", "backup")
		run.expectExit(t, 0)
		c.observe("backup-"+outcome, p23Envelope(t, run.stdout.String()), 0)
	}
	status := backupJourneyFID(t, j.env, j.workspace, "--json", "status")
	status.expectExit(t, 0)
	c.observe("status-backup-unchanged", p23Envelope(t, status.stdout.String()), 0)

	if err := os.Remove(j.configPath); err != nil {
		t.Fatal(err)
	}
	backupJourneyFID(t, j.env, j.workspace, "--json", "backup").expectExit(t, 2)
	status = backupJourneyFID(t, j.env, j.workspace, "--json", "status")
	status.expectExit(t, 0)
	c.observe("status-backup-failed", p23Envelope(t, status.stdout.String()), 0)
}
