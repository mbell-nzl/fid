package main

import "testing"

func TestDoneRefusesInterruptedAssuredDefaultUpdate(t *testing.T) {
	t.Parallel()
	f, task, _ := behindJudgeFixtureForLane(t, "assured")
	approveSuccess(t, approveForTest(f, task, task+"\n", true))
	facts := doneFacts(t, f, task)
	before, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	moveConflictDefault(t, f, false)
	taken, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold := taken["hold"].(map[string]any)["id"].(string)
	args := []string{"--json", "done", task, "--actor", "agent:finisher"}
	got := runDone(t, f, doneRunner(t, facts, nil), args...)
	assertJSONFailureCode(t, got.stderr, "task.done", "done-task-not-in-review")
	lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--interrupted", "--reason", "PR confirmation interrupted", "--idempotency-key", "park-update"), "hold.park")

	// Even a merge of the old reviewed head must not reinstate the replaced
	// reservation or finish a task that has returned to its builder.
	events := startEventCount(t, f.workspace)
	got = runDone(t, f, doneRunner(t, facts, nil), args...)
	if got.err == nil {
		t.Fatalf("done completed an interrupted update: %s", got.stdout)
	}
	assertJSONFailureCode(t, got.stderr, "task.done", "done-task-not-in-review")
	batch, _ := lifecycleResult(t, runDone(t, f, doneRunner(t, facts, nil), "--json", "done", "--actor", "agent:finisher"), "task.done")
	if len(batch["outcomes"].([]any)) != 0 || startEventCount(t, f.workspace) != events {
		t.Fatalf("interrupted update was reconciled: %v", batch)
	}
	after, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	if after["issue"].(map[string]any)["status"] != "in_progress" || after["handoff"].(map[string]any)["id"] != before["handoff"].(map[string]any)["id"] {
		t.Fatalf("interrupted update changed its reservation or hand-off: %v", after)
	}
	resumed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold = resumed["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--waiting", "Resolve the conflict this way?", "--idempotency-key", "wait-for-answer"), "hold.park")
	lifecycleResult(t, f.run("--json", "answer", task, "Yes", "--actor", "human:mark"), "task.answer")
	resumed, _ = lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold = resumed["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", "agent:builder", "--interrupted", "--reason", "Interrupted after answer", "--idempotency-key", "park-after-answer"), "hold.park")
	events = startEventCount(t, f.workspace)
	got = runDone(t, f, doneRunner(t, facts, nil), args...)
	if got.err == nil {
		t.Fatalf("done completed an update interrupted after an answer: %s", got.stdout)
	}
	assertJSONFailureCode(t, got.stderr, "task.done", "done-task-not-in-review")
	if startEventCount(t, f.workspace) != events {
		t.Fatal("answered question allowed a replaced reservation to be reinstated")
	}
}
