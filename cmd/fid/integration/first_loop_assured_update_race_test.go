//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestFirstLoopAssuredUpdatePRChanges(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"during-check", "ready-during-check", "resume", "after-push", "stale-after-push", "merged-during-push", "before-handoff", "renamed-branch", "fork", "wrong-push-remote"} {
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
			case "ready-during-check":
				firstLoopReplaceStub(t, j, "fid-wrapper", "binary = os.environ", `if args[:2] == ["--json", "check"] and any(a.endswith("-update-check") for a in args):
    (Path(os.environ["FIRST_LOOP_STATE"]) / "ready").touch()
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
			// External changes to the PR during a claimed draft update park
			// it. The replaced review reservation cannot be reinstated by done.
			if p21PathString(t, after, "result", "issue", "status") != "in_progress" ||
				p21PathString(t, after, "result", "kept", "mode") != "interrupted" {
				t.Fatalf("unsafe PR state did not park the update: %s", out)
			}
			observation := newDoneObservation(t, j.root, j.binary, j.task, "", map[string]any{"result": p21Path(t, before, "result", "handoff")})
			stdout, stderr, err := observation.run(t, "--json", "done", "--actor", "agent:loop")
			if err != nil || stderr != "" {
				t.Fatalf("reconcile original merged head: %v %s %s", err, stdout, stderr)
			}
			outcomes := p21Path(t, p23Envelope(t, stdout), "result", "outcomes").([]any)
			if len(outcomes) != 0 {
				t.Fatalf("done reconciled an in-progress update: %s", stdout)
			}
			after = w.call("show", j.task)
			if p21PathString(t, after, "result", "handoff", "id") != p21PathString(t, before, "result", "handoff", "id") ||
				p21PathString(t, after, "result", "issue", "status") != "in_progress" {
				t.Fatalf("done changed an interrupted update: %v", after)
			}
		})
	}
}

func TestFirstLoopAssuredPushedUpdateResume(t *testing.T) {
	t.Parallel()
	for _, timing := range []string{"before-confirmation", "after-confirmation", "stale-confirmation"} {
		t.Run(timing, func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, "assured")
			firstLoopLogChecks(t, &j)
			j.run(t, 0)
			firstLoopApproveBehind(t, j)
			w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
			before := w.call("show", j.task)
			firstLoopAdvanceBehind(t, j)
			firstLoopGitHubOrigin(t, j)
			if timing == "stale-confirmation" {
				// GitHub reports the original head after the push and again
				// when the loop resumes, despite the remote ref having moved.
				head := p21PathString(t, before, "result", "handoff", "head")
				p22Write(t, j.state, "pr-observation", `{"headRefOid":`+strconv.Quote(head)+`}`)
				if out := j.run(t, 0); !strings.Contains(out, "need OPEN at the expected head") {
					t.Fatalf("fixture did not interrupt after a stale confirmation: %s", out)
				}
			} else {
				firstLoopInterruptBehind(t, j, "before-handoff")
			}
			pushed, _ := closureRun(t, j.root, "git", "rev-parse", "HEAD")
			pushed = strings.TrimSpace(pushed)
			refs := firstLoopRemoteRefs(t, j)
			if pushed == p21PathString(t, before, "result", "handoff", "head") || !strings.Contains(refs, pushed+"\trefs/heads/") {
				t.Fatalf("fixture did not publish the pending head %s: %s", pushed, refs)
			}
			other := gittest.AddWorktree(t, j.root)
			behindGit(t, other, "checkout", "--detach", "origin/trunk")
			p22Write(t, other, "later.txt", "Default advanced during the interruption\n")
			behindGit(t, other, "add", "later.txt")
			behindGit(t, other, "commit", "-qm", "Advance default again")
			behindGit(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
			// Log the actual hand-off heads to verify that the already pushed
			// version is handed off before the next default merge.
			firstLoopReplaceStub(t, j, "fid-wrapper", "binary = os.environ", `if args[:2] == ["--json", "handoff"]:
    import subprocess
    with (Path(os.environ["FIRST_LOOP_STATE"]) / "resumed-handoffs").open("a") as log:
        log.write(subprocess.check_output(["git", "rev-parse", "HEAD"], text=True))
binary = os.environ`)
			if timing == "before-confirmation" {
				p22Write(t, j.state, "pr-unavailable", "offline")
			} else {
				// The first PR observation succeeds, then confirmation is lost
				// again before the loop can finish handing off its pushed head.
				firstLoopReplaceStub(t, j, "gh", `        print(json.dumps(pr))`, `        if args[-1].endswith(",isDraft") and not (state / "second-outage").exists():
            (state / "second-outage").touch()
            (state / "pr-unavailable").touch()
        print(json.dumps(pr))`)
			}
			assertParked := func(out string) {
				t.Helper()
				parked := w.call("show", j.task)
				if p21PathString(t, parked, "result", "kept", "mode") != "interrupted" ||
					p21PathString(t, parked, "result", "handoff", "id") != p21PathString(t, before, "result", "handoff", "id") ||
					firstLoopRemoteRefs(t, j) != refs {
					t.Fatalf("interruption changed the original reservation or remote ref: %s", out)
				}
				if local, _ := closureRun(t, j.root, "git", "rev-parse", "HEAD"); strings.TrimSpace(local) != pushed {
					t.Fatalf("merged a newer default before handing off the pushed head: %s", out)
				}
			}
			assertParked(j.run(t, 0))
			if err := os.Remove(filepath.Join(j.state, "pr-unavailable")); err != nil {
				t.Fatal(err)
			}
			if timing == "stale-confirmation" {
				if err := os.Remove(filepath.Join(j.state, "pr-observation")); err != nil {
					t.Fatal(err)
				}
			}
			// A different PR head or a dirty published worktree still stops
			// the update. Neither may send a builder to merge a newer default.
			if timing == "before-confirmation" {
				p22Write(t, j.state, "pr-observation", `{"headRefOid":"`+strings.Repeat("b", 40)+`"}`)
				out := j.run(t, 0)
				assertParked(out)
				if !strings.Contains(out, "need OPEN at the expected head") {
					t.Fatalf("wrong remote head was not diagnosed: %s", out)
				}
				if err := os.Remove(filepath.Join(j.state, "pr-observation")); err != nil {
					t.Fatal(err)
				}
			} else {
				p22Write(t, j.root, "local-edit.txt", "Keep this local edit\n")
				out := j.run(t, 0)
				assertParked(out)
				if !strings.Contains(out, "finish its hand-off manually") {
					t.Fatalf("unsafe published update did not give recovery guidance: %s", out)
				}
				if err := os.Remove(filepath.Join(j.root, "local-edit.txt")); err != nil {
					t.Fatal(err)
				}
			}
			checks := 4
			if timing != "before-confirmation" {
				checks++
			}
			firstLoopAssertBehindUpdate(t, j, before, j.run(t, 0), checks, 2, "current")
			heads := strings.Fields(string(readP21File(t, filepath.Join(j.state, "resumed-handoffs"))))
			final := p21PathString(t, w.call("show", j.task), "result", "handoff", "head")
			if len(heads) != 2 || heads[0] != pushed || heads[1] != final || final == pushed {
				t.Fatalf("expected hand-offs of the pushed head and then the newer update: %v", heads)
			}
			behindGit(t, j.root, "merge-base", "--is-ancestor", "origin/trunk", final)
		})
	}
}

func TestFirstLoopAssuredDefaultUpdateRequiresLane(t *testing.T) {
	t.Parallel()
	for _, lane := range []string{"missing", "unknown"} {
		for _, status := range []string{"in_review", "in_progress"} {
			t.Run(lane+"/"+status, func(t *testing.T) {
				t.Parallel()
				j := newFirstLoop(t, "assured")
				firstLoopLogChecks(t, &j)
				j.run(t, 0)
				firstLoopApproveBehind(t, j)
				w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
				before := w.call("show", j.task)
				firstLoopAdvanceBehind(t, j)
				firstLoopGitHubOrigin(t, j)
				refs := firstLoopRemoteRefs(t, j)
				mutation := `issue.pop("lane")`
				if lane == "unknown" {
					mutation = `issue["lane"] = "future-lane"`
				}
				firstLoopReplaceStub(t, j, "fid-wrapper", "os.execv(binary, [binary, *args])", `if args[:2] == ["--json", "show"]:
    import subprocess
    result = subprocess.run([binary, *args], capture_output=True, text=True)
    if result.returncode == 0:
        reply = json.loads(result.stdout)
        issue = reply["result"]["issue"]
        if issue["status"] == `+strconv.Quote(status)+`:
            `+mutation+`
        print(json.dumps(reply))
    else:
        sys.stderr.write(result.stderr)
    sys.exit(result.returncode)
os.execv(binary, [binary, *args])`)
				out := j.run(t, 1)
				after := w.call("show", j.task)
				if !strings.Contains(out, "lane") || firstLoopRemoteRefs(t, j) != refs ||
					p21PathString(t, after, "result", "handoff", "id") != p21PathString(t, before, "result", "handoff", "id") ||
					p21PathString(t, after, "result", "issue", "status") != status {
					t.Fatalf("invalid lane did not stop the update safely: %s", out)
				}
				if status == "in_progress" && p21PathString(t, after, "result", "kept", "mode") != "interrupted" {
					t.Fatalf("invalid lane left an active claim: %v", after)
				}
			})
		}
	}
}

func TestFirstLoopAssuredDraftClaimRefusals(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"conversion-failed", "still-ready", "unavailable-after-conversion", "merged-after-conversion", "changed-head-after-conversion", "changed-source-after-conversion"} {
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
			refs := firstLoopRemoteRefs(t, j)
			events := p21JournalEventCount(t, j.root)
			replacement := `        (state / "ready").unlink()`
			switch scenario {
			case "conversion-failed":
				replacement = `        print("conversion unavailable", file=sys.stderr)
        sys.exit(1)`
			case "still-ready":
				replacement = "        pass"
			case "unavailable-after-conversion":
				replacement += "\n        (state / \"pr-unavailable\").touch()"
			case "merged-after-conversion":
				replacement += "\n        (state / \"pr-observation\").write_text(json.dumps({\"state\":\"MERGED\", \"mergedAt\":\"2026-12-26T00:00:00Z\", \"mergeCommit\":{\"oid\":\"a\"*40}, \"headRefOid\":" + strconv.Quote(head) + "}))"
			case "changed-head-after-conversion":
				replacement += "\n        (state / \"pr-observation\").write_text(json.dumps({\"headRefOid\":\"b\"*40}))"
			case "changed-source-after-conversion":
				replacement += "\n        (state / \"pr-observation\").write_text(json.dumps({\"headRefName\":\"other-branch\"}))"
			}
			firstLoopReplaceStub(t, j, "gh", `        (state / "ready").unlink()`, replacement)
			out := j.run(t, 0)
			after := w.call("show", j.task)
			if !strings.Contains(out, "default update unavailable:") || firstLoopRemoteRefs(t, j) != refs ||
				p21PathString(t, after, "result", "issue", "status") != "in_review" ||
				p21PathString(t, after, "result", "handoff", "id") != p21PathString(t, before, "result", "handoff", "id") {
				t.Fatalf("unsafe draft confirmation changed the reviewed task or its source: %s", out)
			}
			// The loop also retries posting previously recorded reviews.
			// A refusal may record that post, but must never return the task
			// or take a hold.
			for _, eventType := range p21JournalEventTypes(t, j.root)[events:] {
				if eventType != "review.posted" {
					t.Fatalf("draft refusal appended %s", eventType)
				}
			}
			attempts := 0
			for _, call := range j.calls(t) {
				if call["kind"] == "draft" {
					attempts++
					if call["task_status"] != "in_review" {
						t.Fatalf("draft conversion occurred after the claim: %v", call)
					}
				}
			}
			if attempts != 1 {
				t.Fatalf("expected one draft conversion, found %d: %s", attempts, out)
			}
			if scenario == "unavailable-after-conversion" {
				// The conversion succeeded before the claim was interrupted.
				// A later pass must finish the update and make the PR ready.
				if err := os.Remove(filepath.Join(j.state, "pr-unavailable")); err != nil {
					t.Fatal(err)
				}
				firstLoopAssertBehindUpdate(t, j, before, j.run(t, 0), 2, 2, "current")
				assertAssuredDraftCycle(t, j)
			}
		})
	}
}

func TestFirstLoopAssuredResumesExistingConflictWork(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name           string
		resolved, late bool
	}{
		{"merge-in-progress", false, false},
		{"resolved", true, false},
		{"late-merge-in-progress", false, true},
		{"late-resolved", true, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, "assured")
			firstLoopReplaceStub(t, j, "agent", ">= 6:", ">= 8:")
			j.run(t, 0)
			if scenario.late {
				firstLoopAdvanceBehind(t, j)
			}
			other := gittest.AddWorktree(t, j.root)
			behindGit(t, other, "checkout", "--detach", "origin/trunk")
			if scenario.late {
				behindGit(t, other, "rm", "unrelated.txt")
			}
			loopCommit(t, other, "Default branch adds the same file")
			conflictHead, _ := closureRun(t, other, "git", "rev-parse", "HEAD")
			if !scenario.late {
				behindGit(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
			}
			firstLoopGitHubOrigin(t, j)
			cause := "default-conflict"
			if scenario.late {
				cause = "default-behind"
				// Advance the default after the clean return has been claimed,
				// but before the local merge. The real merge now conflicts.
				firstLoopLogChecks(t, &j)
				firstLoopReplaceStub(t, j, "fid-wrapper", "binary = os.environ", `if args[:2] == ["--json", "start"]:
    marker = Path(os.environ["FIRST_LOOP_STATE"]) / "late-default"
    if not marker.exists():
        import subprocess
        subprocess.run(["git", "update-ref", "refs/remotes/origin/trunk", `+strconv.Quote(strings.TrimSpace(conflictHead))+`], check=True)
        marker.touch()
binary = os.environ`)
				w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
				peek := w.wantNext("", false, "rework", j.task)
				if p21PathString(t, peek, "result", "rework", "cause") != cause {
					t.Fatalf("expected clean preview: %v", peek)
				}
			}

			// Leave a clean index with MERGE_HEAD, or commit the resolution,
			// then interrupt before handing the branch off.
			resolve := ""
			if scenario.resolved {
				resolve = `        subprocess.run(["git", "commit", "-qm", "Resolve default conflict"], check=True)
`
			}
			firstLoopReplaceStub(t, j, "agent", "    log(kind=\"build\", context=context, prompt=prompt, merging=merging)", `    marker = state / "conflict-resolution"
    if work["kind"] == "rework" and not marker.exists():
        assert merging, "fixture needs a merge in progress"
        subprocess.run(["git", "checkout", "--ours", "change.txt"], check=True)
        subprocess.run(["git", "add", "change.txt"], check=True)
`+resolve+`        marker.write_text(subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip())
        sys.exit(42)
    if work["kind"] == "resume":
        assert marker.read_text() == subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    log(kind="build", context=context, prompt=prompt, merging=merging)`)
			if !scenario.late {
				firstLoopReplaceStub(t, j, "git", `if args[0] == "fetch":`, `if args[:2] == ["merge", "--no-edit"] and (Path(os.environ["FIRST_LOOP_STATE"]) / "conflict-resolution").exists():
    print("resume must preserve the existing merge or resolution", file=sys.stderr)
    sys.exit(97)
if args[0] == "fetch":`)
			}
			j.run(t, 1)
			marker := strings.TrimSpace(string(readP21File(t, filepath.Join(j.state, "conflict-resolution"))))
			if status, _ := closureRun(t, j.root, "git", "status", "--porcelain"); status != "" {
				t.Fatalf("fixture must have a clean index and worktree: %s", status)
			}
			if head, _ := closureRun(t, j.root, "git", "rev-parse", "HEAD"); strings.TrimSpace(head) != marker {
				t.Fatalf("fixture changed the kept head: %s, want %s", head, marker)
			}
			j.run(t, 0)
			builds := 0
			for _, call := range j.calls(t) {
				if call["kind"] != "build" {
					continue
				}
				builds++
				if builds == 2 {
					work := call["context"].(map[string]any)["work"].(map[string]any)
					if work["kind"] != "resume" || call["merging"] != !scenario.resolved || work["rework"].(map[string]any)["cause"] != cause {
						t.Fatalf("builder did not receive the kept resolution: %v", call)
					}
				}
			}
			if builds != 2 {
				t.Fatalf("expected one original and one resumed builder, got %d", builds)
			}
			behindGit(t, j.root, "merge-base", "--is-ancestor", "origin/trunk", "HEAD")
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
