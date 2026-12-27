//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestFirstLoopAssuredUpdatePRChanges(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"during-check", "resume", "after-push", "stale-after-push", "merged-during-push", "before-handoff", "renamed-branch", "fork", "wrong-push-remote"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, "assured")
			firstLoopLogChecks(t, &j)
			j.run(t, 0)
			w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
			firstLoopApproveBehind(t, j)
			before := w.call("show", j.task)
			head := p21PathString(t, before, "result", "handoff", "head")
			firstLoopAdvanceBehind(t, j)
			firstLoopGitHubOrigin(t, j)
			originalRefs := firstLoopRemoteRefs(t, j)
			switch scenario {
			case "during-check":
				firstLoopReplaceStub(t, j, "fid-wrapper", "binary = os.environ", `if args[:2] == ["--json", "check"] and any(a.endswith("-update-check") for a in args):
    (Path(os.environ["FIRST_LOOP_STATE"]) / "pr-observation").write_text(json.dumps({"state":"MERGED", "mergedAt":"2026-12-26T00:00:00Z", "mergeCommit":{"oid":"a"*40}, "headRefOid":`+strconv.Quote(head)+`}))
binary = os.environ`)
			case "resume":
				firstLoopReplaceStub(t, j, "fid-wrapper", "binary = os.environ", `if args[:2] == ["--json", "check"] and any(a.endswith("-update-check") for a in args):
    marker = Path(os.environ["FIRST_LOOP_STATE"]) / "interrupted"
    if not marker.exists():
        marker.touch()
        print("interrupted before check", file=sys.stderr)
        sys.exit(1)
binary = os.environ`)
				if out := j.run(t, 1); !strings.Contains(out, "interrupted before check") {
					t.Fatalf("fixture did not interrupt: %s", out)
				}
				firstLoopMarkMerged(t, j, head)
			case "after-push":
				p22Write(t, j.state, "pr-unavailable-after-push", head)
			case "stale-after-push":
				p22Write(t, j.state, "pr-observation", `{"headRefOid":`+strconv.Quote(head)+`}`)
			case "merged-during-push":
				p22Write(t, j.state, "pr-merged-after-push", head)
			case "before-handoff":
				firstLoopInterruptBehind(t, j, scenario)
				firstLoopAssertBehindUpdate(t, j, before, j.run(t, 0), 3, 2, "current")
				return
			case "renamed-branch":
				behindGit(t, j.root, "branch", "-m", "local-rename")
			case "fork":
				p22Write(t, j.state, "pr-observation", `{"isCrossRepository":true}`)
			case "wrong-push-remote":
				behindGit(t, j.root, "remote", "set-url", "--push", "origin", "https://github.com/other/repo.git")
			}
			out := j.run(t, 0)
			after := w.call("show", j.task)
			if p21PathString(t, after, "result", "handoff", "id") != p21PathString(t, before, "result", "handoff", "id") {
				t.Fatalf("unsafe replacement of the original hand-off: %s", out)
			}
			pushed := scenario == "after-push" || scenario == "stale-after-push" || scenario == "merged-during-push"
			if changed := firstLoopRemoteRefs(t, j) != originalRefs; changed != pushed {
				t.Fatalf("unexpected push: changed=%t, want %t: %s", changed, pushed, out)
			}
			if scenario == "renamed-branch" || scenario == "fork" || scenario == "wrong-push-remote" {
				if p21PathString(t, after, "result", "issue", "status") != "in_review" {
					t.Fatalf("unsafe claim: %s", out)
				}
				return
			}
			if scenario == "after-push" || scenario == "stale-after-push" {
				marker := "pr-unavailable-after-push"
				if scenario == "stale-after-push" {
					marker = "pr-observation"
				}
				if err := os.Remove(filepath.Join(j.state, marker)); err != nil {
					t.Fatal(err)
				}
				out = j.run(t, 0)
				firstLoopAssertBehindUpdate(t, j, before, out, 3, 2, "current")
				return
			}
			for _, call := range j.calls(t) {
				if call["kind"] == "build" && call["context"].(map[string]any)["work"].(map[string]any)["kind"] != "new" {
					t.Fatalf("merged PR returned to builder: %v", call)
				}
			}
			observation := newDoneObservation(t, j.root, j.binary, j.task, "", map[string]any{"result": p21Path(t, before, "result", "handoff")})
			stdout, stderr, err := observation.run(t, "--json", "done", "--actor", "agent:loop")
			if err != nil || stderr != "" {
				t.Fatalf("reconcile original merged head: %v %s %s", err, stdout, stderr)
			}
			outcomes := p21Path(t, p23Envelope(t, stdout), "result", "outcomes").([]any)
			if len(outcomes) != 1 {
				t.Fatalf("reconciliation did not find the interrupted task: %s", stdout)
			}
			outcome := outcomes[0].(map[string]any)
			if outcome["status"] != "completed" || outcome["completion"].(map[string]any)["handoff_id"] != p21PathString(t, before, "result", "handoff", "id") {
				t.Fatalf("did not complete original hand-off: %s", stdout)
			}
		})
	}
}

func firstLoopMarkMerged(t *testing.T, j firstLoop, head string) {
	t.Helper()
	p22Write(t, j.state, "pr-observation", `{"state":"MERGED","mergedAt":"2026-12-26T00:00:00Z","mergeCommit":{"oid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"headRefOid":`+strconv.Quote(head)+`}`)
}

func firstLoopRemoteRefs(t *testing.T, j firstLoop) string {
	t.Helper()
	refs, _ := closureRun(t, j.root, "git", "ls-remote", firstLoopPushTarget(t, j), "refs/heads/*")
	return refs
}
