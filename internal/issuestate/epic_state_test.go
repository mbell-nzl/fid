package issuestate

import "testing"

func TestInEpicStateIsOwnedByMergeObservation(t *testing.T) {
	t.Parallel()
	if got, ok := CategoryForState("task-default", "in_epic"); !ok || got != "started" {
		t.Fatalf("in_epic category = %q, present %t, want started", got, ok)
	}
	if IsAllowedEdge("task-default", "in_epic", "cancelled") {
		t.Fatal("an in-epic task cannot be cancelled")
	}
	if !OwnsMove("epic.task-merge-observed", "task", "in_review", "in_epic") || OwnsMove("task.finished", "task", "in_epic", "done") || OwnsMove("issue.transitioned", "task", "in_review", "in_epic") {
		t.Fatal("in_epic must be entered by its merge observation only")
	}
}
