//go:build integration

package integration

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestFirstLoopDefaultBehind(t *testing.T) {
	t.Parallel()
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
	out := j.run(t, 0)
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
	if builds != 1 || checks != 2 || reviews != 1 || judges != 1 {
		t.Fatalf("builds=%d checks=%d reviews=%d judges=%d: %s", builds, checks, reviews, judges, out)
	}
	after := w.call("show", j.task)
	oldH := p21Path(t, before, "result", "handoff").(map[string]any)
	newH := p21Path(t, after, "result", "handoff").(map[string]any)
	if newH["head"] == oldH["head"] || newH["id"] == oldH["id"] || newH["pr"] != oldH["pr"] {
		t.Fatalf("update did not replace the hand-off: %v -> %v", oldH, newH)
	}
	behindApproval(t, j.root, j.task, map[string]any{"result": newH}, "current")
	for _, raw := range p21Path(t, w.call("review", "list", j.task), "result", "rounds").([]any) {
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
