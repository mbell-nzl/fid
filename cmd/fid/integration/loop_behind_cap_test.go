//go:build integration

package integration

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func loopBehindCapContract(t *testing.T, c *loopContract) {
	t.Helper()
	j := newFirstLoop(t, "approve")
	raw := string(readP21File(t, filepath.Join(j.root, ".fid.toml")))
	raw = strings.Replace(raw, "[lanes.standard]", "[lanes.standard]\nauto_merge=true", 1) + "\n[merge]\nrequired_github_checks=['quality']\nmax_behind_updates=1\n"
	p22Write(t, j.root, ".fid.toml", raw)
	behindGit(t, j.root, "add", ".fid.toml")
	behindGit(t, j.root, "commit", "-qm", "Bound clean update fixture")
	behindGit(t, j.root, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	firstLoopReplaceStub(t, j, "agent", `"verdict":"HOLD"`, `"verdict":"MERGE"`)
	j.run(t, 0)
	other := gittest.AddWorktree(t, j.root)
	behindGit(t, other, "checkout", "--detach", "origin/trunk")
	for _, text := range []string{"First clean update", "Behind again"} {
		p22Write(t, other, "unrelated.txt", text+"\n")
		behindGit(t, other, "add", "unrelated.txt")
		behindGit(t, other, "commit", "-qm", text)
		behindGit(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
		if text == "First clean update" {
			j.run(t, 0)
		}
	}
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	capped := w.wantNext("", true, "none", "")
	if p21PathString(t, capped, "result", "waiting", "kind") != "default-behind-cap" {
		t.Fatalf("cap missing: %v", capped)
	}
	loopQueueReason(t, capped, j.task, "default-behind-cap-reached")
	c.observe("next-behind-cap", capped, 0)
	w.call("rework", "allow", j.task, "--rounds", "1", "--actor", "human:mark", "--reason", "One more update")
	w.wantNext("", false, "rework", j.task)
}
