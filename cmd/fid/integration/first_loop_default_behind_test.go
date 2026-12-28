//go:build integration

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestFirstLoopDefaultBehind(t *testing.T) {
	t.Parallel()
	firstLoopDefaultBehind(t, "")
}

func TestFirstLoopDefaultBehindResume(t *testing.T) {
	t.Parallel()
	for _, interruption := range []string{"before-merge", "after-merge", "before-handoff"} {
		t.Run(interruption, func(t *testing.T) {
			t.Parallel()
			firstLoopDefaultBehind(t, interruption)
		})
	}
}

func TestFirstLoopAssuredDefaultBehind(t *testing.T) {
	t.Parallel()
	for _, approved := range []bool{false, true} {
		t.Run(fmt.Sprintf("approved=%t", approved), func(t *testing.T) {
			t.Parallel()
			j := newFirstLoop(t, "assured")
			firstLoopLogChecks(t, &j)
			j.run(t, 0)
			w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
			before := w.call("show", j.task)
			// The fixture's judge says HOLD. Both a sealed HOLD and one Mark
			// has seen permit the clean update.
			approvalState := "missing"
			if approved {
				firstLoopApproveBehind(t, j)
				approvalState = "current"
				// Mark might be about to merge. A current base must not return.
				w.wantNext("", false, "none", "")
				j.run(t, 0)
			}
			firstLoopAdvanceBehind(t, j)
			firstLoopGitHubOrigin(t, j)
			// An open but unreachable PR must wait, then update on the next pass.
			if !approved {
				marker := filepath.Join(j.state, "pr-unavailable")
				p22Write(t, j.state, "pr-unavailable", "offline")
				out := j.run(t, 0)
				after := w.call("show", j.task)
				if !strings.Contains(out, `"status": "github-unavailable"`) || !strings.Contains(out, "default update unavailable: PR open state unavailable") || p21PathString(t, after, "result", "handoff", "id") != p21PathString(t, before, "result", "handoff", "id") || p21PathString(t, after, "result", "issue", "status") != "in_review" {
					t.Fatalf("unavailable open PR did not retain its hand-off: %s", out)
				}
				if err := os.Remove(marker); err != nil {
					t.Fatal(err)
				}
			}
			out := j.run(t, 0)
			firstLoopAssertBehindUpdate(t, j, before, out, 2, 2, approvalState)
			assertAssuredDraftCycle(t, j)
			after := w.call("show", j.task)
			if p21Path(t, after, "result", "merge_readiness", "ready") != false {
				t.Fatal("Assured hand-off became eligible for automatic merge")
			}
			newHead := p21PathString(t, after, "result", "handoff", "head")
			branch, _ := closureRun(t, j.root, "git", "branch", "--show-current")
			remote, _ := closureRun(t, j.root, "git", "ls-remote", firstLoopPushTarget(t, j), "refs/heads/"+strings.TrimSpace(branch))
			if refs := strings.Fields(remote); len(refs) != 2 || refs[0] != newHead {
				t.Fatalf("updated hand-off differs from pushed head: %v", refs)
			}
			assertJudge := func(sealed bool) {
				t.Helper()
				rounds := p21Path(t, w.call("review", "list", j.task), "result", "rounds").([]any)
				judge := rounds[2].(map[string]any)
				old := p21Path(t, before, "result", "judge_rounds").([]any)[0].(map[string]any)
				if judge["id"] != old["id"] || judge["current"] != true || (judge["sealed"] == true) != sealed {
					t.Fatalf("judge lost currency or sealing: %v", judge)
				}
				if sealed && (judge["verdict"] != "" || judge["person_call"] != nil) || !sealed && judge["verdict"] != "HOLD" {
					t.Fatalf("judge visibility: %v", judge)
				}
			}
			assertJudge(!approved)
			if !approved {
				firstLoopApproveBehind(t, j)
				assertJudge(false)
			}
			beforeIntent := p21JournalEventCount(t, j.root)
			handoff := p21PathString(t, after, "result", "handoff", "id")
			_, stderr, err := closureRunCommand(j.root, j.binary, "--json", "merge", "record", j.task, "--handoff", handoff, "--head", newHead, "--actor", "agent:loop", "--attempt", "assured-update")
			if err == nil || !strings.Contains(stderr, "automatic merge requires merge_readiness") || p21JournalEventCount(t, j.root) != beforeIntent {
				t.Fatalf("approved Assured update admitted an automatic merge: %v %s", err, stderr)
			}
		})
	}
}

func assertAssuredDraftCycle(t *testing.T, j firstLoop) {
	t.Helper()
	draft, checked, ready := -1, -1, -1
	for i, call := range j.calls(t) {
		switch call["kind"] {
		case "draft":
			if draft != -1 || call["task_status"] != "in_review" {
				t.Fatalf("PR was not converted to draft before the claim: %v", call)
			}
			draft = i
		case "check":
			if strings.HasSuffix(call["key"].(string), "-update-check") {
				checked = i
			}
		case "ready":
			ready = i
		}
	}
	if draft < 0 || checked <= draft || ready <= checked {
		t.Fatalf("expected draft, update check and ready in that order, got %d, %d, %d", draft, checked, ready)
	}
}

func TestFirstLoopAssuredAlreadyMerged(t *testing.T) {
	t.Parallel()
	for _, strategy := range []string{"merge", "squash", "squash-renamed", "advanced-squash-renamed"} {
		t.Run(strategy, func(t *testing.T) {
			t.Parallel()
			firstLoopAssuredAlreadyMerged(t, strategy)
		})
	}
}

func TestFirstLoopAssuredDirectionalDefaultBehind(t *testing.T) {
	t.Parallel()
	j := newFirstLoop(t, "assured")
	p22Write(t, j.root, ".gitattributes", "change.txt merge=keep\n")
	p22Write(t, j.root, "change.txt", "base content\n")
	behindGit(t, j.root, "config", "merge.keep.driver", "true")
	behindGit(t, j.root, "add", ".gitattributes", "change.txt")
	behindGit(t, j.root, "commit", "-qm", "Configure directional merge driver")
	behindGit(t, j.root, "push", "-q", "origin", "HEAD:trunk")
	firstLoopReplaceStub(t, j, "agent", ">= 6:", ">= 8:")
	firstLoopReplaceStub(t, j, "agent", `    Path("change.txt").write_text(os.environ["LOOP_SESSION"] + "\n")`, `    if first:
        Path("change.txt").write_text("reviewed change\n")
    else:
        assert Path("change.txt").read_text() == "reviewed change\n", "update lost the reviewed change"
        Path("change.txt").write_text("updated change\n")`)
	j.run(t, 0)
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	firstLoopApproveBehind(t, j)
	before := w.call("show", j.task)
	head := p21PathString(t, before, "result", "handoff", "head")
	other := gittest.AddWorktree(t, j.root)
	behindGit(t, other, "checkout", "--detach", "origin/trunk")
	p22Write(t, other, "change.txt", "default branch change\n")
	// With the same test file already on default, the forward preview adds
	// nothing. The actual update retains a different change.txt.
	p22Write(t, other, "change_test.go", "package example\n")
	behindGit(t, other, "add", "change.txt", "change_test.go")
	behindGit(t, other, "commit", "-qm", "Advance default with different content")
	behindGit(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	tree, _ := closureRun(t, j.root, "git", "rev-parse", "origin/trunk^{tree}")
	forward, _ := closureRun(t, j.root, "git", "merge-tree", "--write-tree", "origin/trunk", head)
	reverse, _ := closureRun(t, j.root, "git", "merge-tree", "--write-tree", head, "origin/trunk")
	if tree != forward || tree == reverse {
		t.Fatalf("fixture needs a directional no-op: default=%s forward=%s reverse=%s", tree, forward, reverse)
	}
	firstLoopGitHubOrigin(t, j)
	peek := w.wantNext("", false, "rework", j.task)
	if cause := p21PathString(t, peek, "result", "rework", "cause"); cause != "default-behind" {
		t.Fatalf("directional update cause=%s", cause)
	}
	out := j.run(t, 0)
	builds, reviews, judges := 0, 0, 0
	for _, call := range j.calls(t) {
		switch call["kind"] {
		case "build":
			builds++
			if builds == 2 {
				work := call["context"].(map[string]any)["work"].(map[string]any)
				if work["kind"] != "rework" || work["rework"].(map[string]any)["cause"] != "default-behind" || call["merging"] != false {
					t.Fatalf("builder did not receive the clean directional update: %v", call)
				}
			}
		case "review":
			reviews++
		case "judge":
			judges++
		}
	}
	if builds != 2 || reviews != 4 || judges != 2 || strings.Contains(out, "without a builder session") {
		t.Fatalf("changed fingerprint did not go through builder and reviews: builds=%d reviews=%d judges=%d: %s", builds, reviews, judges, out)
	}
	after := w.call("show", j.task)
	newH := p21Path(t, after, "result", "handoff").(map[string]any)
	if newH["head"] == head || newH["id"] == p21PathString(t, before, "result", "handoff", "id") {
		t.Fatalf("directional update did not replace hand-off: %v", newH)
	}
	behindGit(t, j.root, "merge-base", "--is-ancestor", "origin/trunk", newH["head"].(string))
	behindApproval(t, j.root, j.task, map[string]any{"result": newH}, "stale")
}

func firstLoopAssuredAlreadyMerged(t *testing.T, strategy string) {
	t.Helper()
	j := newFirstLoop(t, "assured")
	// Leave enough stub sessions for a broken loop to replace the hand-off,
	// so this regression fails on the observable loss of the original work.
	firstLoopReplaceStub(t, j, "agent", ">= 6:", ">= 8:")
	j.run(t, 0)
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	firstLoopApproveBehind(t, j)
	before := w.call("show", j.task)
	head := p21PathString(t, before, "result", "handoff", "head")
	firstLoopMergeReviewedHead(t, j, head, strategy)
	firstLoopGitHubOrigin(t, j)
	p22Write(t, j.state, "pr-unavailable", "offline")
	// The default contains the reviewed work but GitHub cannot confirm the
	// merge yet. Retain the hand-off for a later reconciliation by done.
	out := j.run(t, 0)
	if !strings.Contains(out, `"status": "github-unavailable"`) {
		t.Fatalf("expected unavailable merge confirmation: %s", out)
	}
	builds := 0
	for _, call := range j.calls(t) {
		if call["kind"] == "build" {
			builds++
		}
	}
	after := w.call("show", j.task)
	if builds != 1 || p21PathString(t, after, "result", "issue", "status") != "in_review" ||
		p21PathString(t, after, "result", "handoff", "id") != p21PathString(t, before, "result", "handoff", "id") ||
		p21PathString(t, after, "result", "handoff", "head") != head {
		t.Fatalf("already merged work returned to builder or lost the original hand-off: builds=%d; head=%s -> %s", builds, head, p21PathString(t, after, "result", "handoff", "head"))
	}
	// When GitHub is available again, it reports the original reviewed head
	// and successful merge CI. The retained hand-off must still admit done.
	observation := newDoneObservation(t, j.root, j.binary, j.task, "", map[string]any{"result": p21Path(t, before, "result", "handoff")})
	observation.pr["isDraft"] = false
	observation.requests[donePRRequest+",isDraft"] = map[string]any{"body": observation.pr}
	stdout, stderr, err := observation.run(t, "--json", "next", "--claim", "--actor", w.actor, "--model", "codex/gpt-6.1-sol")
	if err != nil || stderr != "" || p21PathString(t, p23Envelope(t, stdout), "result", "kind") != "none" {
		t.Fatalf("confirmed merged PR was returned to its builder: %v %s %s", err, stdout, stderr)
	}
	stdout, stderr, err = observation.run(t, "--json", "done", j.task, "--actor", "agent:loop", "--idempotency-key", "reconcile")
	if err != nil || stderr != "" {
		t.Fatalf("reconcile original merged head: %v %s %s", err, stdout, stderr)
	}
	completed := p23Envelope(t, stdout)
	if p21PathString(t, completed, "result", "status") != "done" ||
		p21PathString(t, completed, "result", "completion", "handoff_id") != p21PathString(t, before, "result", "handoff", "id") {
		t.Fatalf("completion did not use the original hand-off: %v", completed)
	}
}

// GitHub observations use a stubbed canonical origin and all pushes continue
// to use the local temporary bare repository.
func firstLoopGitHubOrigin(t *testing.T, j firstLoop) {
	t.Helper()
	local, _ := closureRun(t, j.root, "git", "remote", "get-url", "origin")
	p22Write(t, j.state, "local-push-target", strings.TrimSpace(local))
	behindGit(t, j.root, "remote", "set-url", "origin", "https://github.com/mbell-nzl/fid.git")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	// The child sees the canonical configuration. All its pushes go to our
	// fixture bare repository, and network fetches are forbidden.
	script := `#!/usr/bin/env python3
import os, sys
from pathlib import Path
args = sys.argv[1:]
if args[0] == "fetch":
    sys.exit("network fetch forbidden")
if args[0] == "push":
    if args.count("origin") != 1:
        sys.exit("fixture push requires origin")
    target = (Path(os.environ["FIRST_LOOP_STATE"]) / "local-push-target").read_text()
    args = [target if a == "origin" else a for a in args]
os.execv(` + strconv.Quote(realGit) + `, [` + strconv.Quote(realGit) + `, *args])
`
	if err := os.WriteFile(filepath.Join(j.state, "bin", "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

func firstLoopPushTarget(t *testing.T, j firstLoop) string {
	t.Helper()
	return string(readP21File(t, filepath.Join(j.state, "local-push-target")))
}

func firstLoopMergeReviewedHead(t *testing.T, j firstLoop, head, strategy string) {
	t.Helper()
	other := gittest.AddWorktree(t, j.root)
	behindGit(t, other, "checkout", "--detach", "origin/trunk")
	if strategy == "advanced-squash-renamed" {
		p22Write(t, other, "prior.txt", "Unrelated change before squash\n")
		behindGit(t, other, "add", "prior.txt")
		behindGit(t, other, "commit", "-qm", "Advance default before squash")
	}
	if strategy == "merge" {
		behindGit(t, other, "merge", "--no-ff", "--no-edit", head)
		behindGit(t, other, "merge-base", "--is-ancestor", head, "HEAD")
	} else {
		behindGit(t, other, "merge", "--squash", head)
		behindGit(t, other, "commit", "-qm", "Squash reviewed change")
		if strategy == "advanced-squash-renamed" {
			if diff, _ := closureRun(t, other, "git", "diff", "--name-only", head, "HEAD"); strings.TrimSpace(diff) != "prior.txt" {
				t.Fatalf("unexpected advanced squash difference: %s", diff)
			}
		} else {
			behindGit(t, other, "diff", "--exit-code", head, "HEAD")
		}
		_, stderr, err := closureRunCommand(other, "git", "merge-base", "--is-ancestor", head, "HEAD")
		if err == nil || processExitCode(t, err) != 1 {
			t.Fatalf("squashed head still an ancestor or comparison failed: %v %s", err, stderr)
		}
	}
	behindGit(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	if strategy != "merge" {
		firstLoopAdvanceBehind(t, j)
		if strings.HasSuffix(strategy, "squash-renamed") {
			behindGit(t, other, "checkout", "--detach", "origin/trunk")
			behindGit(t, other, "mv", "change.txt", "renamed.txt")
			behindGit(t, other, "mv", "change_test.go", "renamed_test.go")
			behindGit(t, other, "commit", "-qm", "Rename the squash-merged files")
			behindGit(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
		}
		// After the unrelated commit the preview still adds nothing. After
		// the renames it adds the old paths, even though the squash is in
		// the default's history.
		tree, _ := closureRun(t, j.root, "git", "rev-parse", "origin/trunk^{tree}")
		preview, _ := closureRun(t, j.root, "git", "merge-tree", "--write-tree", "origin/trunk", head)
		if (tree == preview) != (strategy == "squash") {
			t.Fatalf("unexpected %s preview: default=%s preview=%s", strategy, tree, preview)
		}
	}
}

func firstLoopDefaultBehind(t *testing.T, interruption string) {
	t.Helper()
	j := newFirstLoop(t, "approve")
	policy := string(readP21File(t, filepath.Join(j.root, ".fid.toml")))
	policy = strings.Replace(policy, "[lanes.standard]", "[lanes.standard]\nauto_merge=true", 1) + "\n[merge]\nrequired_github_checks=['quality']\n"
	p22Write(t, j.root, ".fid.toml", policy)
	behindGit(t, j.root, "add", ".fid.toml")
	behindGit(t, j.root, "commit", "-qm", "Enable delegated merge fixture")
	behindGit(t, j.root, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	firstLoopReplaceStub(t, j, "agent", `"verdict":"HOLD"`, `"verdict":"MERGE"`)
	firstLoopLogChecks(t, &j)
	j.run(t, 0)
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	before := w.call("show", j.task)
	firstLoopApproveBehind(t, j)
	firstLoopAdvanceBehind(t, j)
	wantChecks := 2 + firstLoopInterruptBehind(t, j, interruption)
	out := j.run(t, 0)
	firstLoopAssertBehindUpdate(t, j, before, out, wantChecks, 1, "current")
}

func firstLoopApproveBehind(t *testing.T, j firstLoop) {
	t.Helper()
	if _, stderr, err := approvalCorpusCommand(t, j.root, j.binary, "--json", "approve", j.task, "--actor", "human:mark", "--reason", "Reviewed", "--idempotency-key", "approval"); err != nil {
		t.Fatalf("approve: %v %s", err, stderr)
	}
}

func firstLoopAdvanceBehind(t *testing.T, j firstLoop) {
	t.Helper()
	other := gittest.AddWorktree(t, j.root)
	behindGit(t, other, "checkout", "--detach", "origin/trunk")
	p22Write(t, other, "unrelated.txt", "Advance the default without a conflict\n")
	behindGit(t, other, "add", "unrelated.txt")
	behindGit(t, other, "commit", "-qm", "Advance default")
	behindGit(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
}

func firstLoopInterruptBehind(t *testing.T, j firstLoop, interruption string) int {
	t.Helper()
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	extraChecks := 0
	if interruption == "before-handoff" {
		// Interrupt the actual loop after its merge and check, before the
		// hand-off. Its error handler must park the update for restart.
		firstLoopReplaceStub(t, j, "fid-wrapper", "binary = os.environ", `if args[:2] == ["--json", "handoff"] and any(a.endswith("-update-handoff") for a in args):
    marker = Path(os.environ["FIRST_LOOP_STATE"]) / "update-interrupted"
    if not marker.exists():
        marker.touch()
        print("simulated interruption before update hand-off", file=sys.stderr)
        sys.exit(1)
binary = os.environ`)
		if out := j.run(t, 1); !strings.Contains(out, "simulated interruption before update hand-off") {
			t.Fatalf("update was not interrupted before hand-off: %s", out)
		}
		extraChecks++
	} else if interruption != "" {
		taken := w.wantNext("", true, "rework", j.task)
		if interruption == "after-merge" {
			behindGit(t, j.root, "merge", "--no-edit", "origin/trunk")
		}
		// Repeated interruptions exercise provenance through replacement holds.
		for i := range 2 {
			hold := p21PathString(t, taken, "result", "hold", "id")
			w.call("park", "--hold", hold, "--actor", w.actor, "--interrupted", "--reason", "Update interrupted", "--idempotency-key", fmt.Sprintf("interrupt-update-%d", i))
			if i == 0 {
				taken = w.wantNext("", true, "resume", j.task)
			}
		}
	}
	if interruption != "" {
		w.wantNext("", false, "resume", j.task)
	}
	return extraChecks
}

func firstLoopAssertBehindUpdate(t *testing.T, j firstLoop, before map[string]any, out string, wantChecks, wantReviews int, approvalState string) {
	t.Helper()
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	builds, checks, reviews, judges := 0, 0, 0, 0
	for _, call := range j.calls(t) {
		switch call["kind"] {
		case "build":
			builds++
		case "check":
			checks++
		case "review":
			reviews++
		case "judge":
			judges++
		}
	}
	if builds != 1 || checks != wantChecks || reviews != wantReviews || judges != 1 {
		t.Fatalf("builds=%d checks=%d reviews=%d judges=%d: %s", builds, checks, reviews, judges, out)
	}
	if !strings.Contains(out, "without a builder session") {
		t.Fatalf("clean update did not use the loop shortcut: %s", out)
	}
	after := w.call("show", j.task)
	oldH := p21Path(t, before, "result", "handoff").(map[string]any)
	newH := p21Path(t, after, "result", "handoff").(map[string]any)
	if newH["head"] == oldH["head"] || newH["id"] == oldH["id"] || newH["pr"] != oldH["pr"] {
		t.Fatalf("update did not replace the hand-off: %v -> %v", oldH, newH)
	}
	behindApproval(t, j.root, j.task, map[string]any{"result": newH}, approvalState)
	rounds := p21Path(t, w.call("review", "list", j.task), "result", "rounds").([]any)
	if len(rounds) != wantReviews+1 {
		t.Fatalf("update added review rounds: %v", rounds)
	}
	for _, raw := range rounds {
		if raw.(map[string]any)["current"] != true {
			t.Fatalf("stale round: %v", raw)
		}
	}
	for _, raw := range p21Path(t, after, "result", "checks").([]any) {
		c := raw.(map[string]any)
		if c["required"] != true {
			continue
		}
		result := c["result"].(map[string]any)
		if c["satisfied"] != true || result["tree"].(map[string]any)["head"] != newH["head"] {
			t.Fatalf("no new check receipt at updated head: %v", c)
		}
	}
}
