//go:build integration

package integration

import (
	"fmt"
	"path/filepath"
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
	if _, stderr, err := approvalCorpusCommand(t, j.root, j.binary, "--json", "approve", j.task, "--actor", "human:mark", "--reason", "Reviewed", "--idempotency-key", "approval"); err != nil {
		t.Fatalf("approve: %v %s", err, stderr)
	}
	other := gittest.AddWorktree(t, j.root)
	behindGit(t, other, "checkout", "--detach", "origin/trunk")
	p22Write(t, other, "unrelated.txt", "Advance the default without a conflict\n")
	behindGit(t, other, "add", "unrelated.txt")
	behindGit(t, other, "commit", "-qm", "Advance default")
	behindGit(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	wantChecks := 2 + firstLoopInterruptBehind(t, j, interruption)
	out := j.run(t, 0)
	firstLoopAssertBehindUpdate(t, j, before, out, wantChecks)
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

func firstLoopAssertBehindUpdate(t *testing.T, j firstLoop, before map[string]any, out string, wantChecks int) {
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
	if builds != 1 || checks != wantChecks || reviews != 1 || judges != 1 {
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
	behindApproval(t, j.root, j.task, map[string]any{"result": newH}, "current")
	rounds := p21Path(t, w.call("review", "list", j.task), "result", "rounds").([]any)
	if len(rounds) != 2 {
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
