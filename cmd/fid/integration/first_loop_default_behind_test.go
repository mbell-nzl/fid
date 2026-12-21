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
	firstLoopReplaceStub(t, j, "agent", `    log(kind="build", context=context, prompt=prompt, merging=merging)`, `    if work.get("rework", {}).get("cause") == "default-behind":
        subprocess.run(["git", "merge-base", "--is-ancestor", work["rework"]["default_commit"], "HEAD"], check=True)
    log(kind="build", context=context, prompt=prompt, merging=merging)`)
	j.run(t, 0)
	other := gittest.AddWorktree(t, j.root)
	behindGit(t, other, "checkout", "--detach", "origin/trunk")
	p22Write(t, other, "unrelated.txt", "Advance the default without a conflict\n")
	behindGit(t, other, "add", "unrelated.txt")
	behindGit(t, other, "commit", "-qm", "Advance default")
	behindGit(t, other, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	j.run(t, 0)
	builds := 0
	for _, call := range j.calls(t) {
		if call["kind"] == "build" {
			builds++
			if builds == 2 {
				work := call["context"].(map[string]any)["work"].(map[string]any)
				if work["kind"] != "rework" || work["rework"].(map[string]any)["cause"] != "default-behind" {
					t.Fatalf("builder did not receive behind update: %v", work)
				}
			}
		}
	}
	if builds != 2 {
		t.Fatalf("builds=%d, want two", builds)
	}
}
