//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestFirstLoopDraftReadinessEpicScope(t *testing.T) {
	t.Parallel()
	j := newFirstLoop(t, "approve")
	w := loopWorker{t, j.binary, j.root, "agent:sol-builder"}
	scope := w.create("epic", "Loop epic", "")
	outside := w.create("epic", "Outside epic", "")
	j.task = w.create("task", "Outside task", outside)
	approveJourneyEpic(t, j.root, outside)
	w.build(outside, j.task, "outside")
	reviewer := loopWorker{t, j.binary, gittest.AddWorktree(t, j.root), "agent:reviewer"}
	reviewer.wantNext(outside, true, "review", j.task)
	loopRound(reviewer, j.task, "APPROVE", "outside-review", []string{"code"})

	status := w.call("status")
	var awaitingMerge bool
	for _, raw := range p21Path(t, status, "result", "needs_you").([]any) {
		item := raw.(map[string]any)
		if item["kind"] == "merge" && item["subject"].(map[string]any)["id"] == j.task {
			awaitingMerge = true
		}
	}
	if !awaitingMerge {
		t.Fatalf("outside task must be eligible for readiness: %v", status)
	}

	j.env = append(j.env, "LOOP_EPIC="+scope, "FIRST_LOOP_TASK="+j.task)
	j.run(t, 0) // Both startup and idle reconciliation see the outside task.
	if _, err := os.Stat(filepath.Join(j.state, "ready")); !os.IsNotExist(err) {
		t.Fatalf("outside task's draft PR was marked ready: %v", err)
	}
}
