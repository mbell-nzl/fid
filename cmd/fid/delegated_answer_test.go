package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDelegatedAnswerAuthorityAndReplay(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t, false)
	task := createAcceptanceTask(t, f, "human:mark", "task", "")
	claim, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:claude-builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold := claim["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:claude-builder", "--idempotency-key", "start"), "task.start")
	parked := parkWaiting(t, f, hold, waitingQuestion, "waiting")
	args := []string{"--json", "answer", task, "Exclude authentication failures.", "--actor", "agent:orchestrator", "--idempotency-key", "delegate"}

	// Neither a worktree edit nor a branch commit is delegation.
	appendPolicy(t, f.workspace, "\n[actors]\norchestrators=['agent:orchestrator']\n")
	assertJSONFailureCode(t, f.run(args...).stderr, "task.answer", "authority-denied")
	commit := policyCommit(t, f.workspace)
	assertJSONFailureCode(t, f.run(args...).stderr, "task.answer", "authority-denied")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/main", commit)
	before := startEventCount(t, f.workspace)
	assertJSONFailureCode(t, f.run("--json", "answer", task, "Wrong", "--actor", "agent:claude-builder").stderr, "task.answer", "authority-denied")
	assertJSONFailureCode(t, f.run("--json", "takeover", task, "--actor", "agent:orchestrator", "--reason", "Continue").stderr, "task.takeover", "authority-denied")
	if n := startEventCount(t, f.workspace); n != before {
		t.Fatalf("refused actions wrote %d events", n-before)
	}

	first := f.run(args...)
	answered, _ := lifecycleResult(t, first, "task.answer")
	if answered["question_id"] != parked["question_id"] {
		t.Fatalf("answered the wrong question: %v", answered)
	}
	want := map[string]any{"question_id": parked["question_id"], "question": waitingQuestion, "text": answered["answer"], "decision_id": answered["decision_id"], "actor": "agent:orchestrator"}
	assertAnswerViews(t, f, task, want)
	query := "SELECT d.id,d.kind,d.actor,d.binding_id,d.binding_json,p.source_commit FROM person_decisions d JOIN policy_snapshots p ON p.sequence=json_extract(d.binding_json,'$.policy_snapshot') WHERE d.kind='answer'"
	rows := f.run("sql", query)
	for _, value := range []string{fmt.Sprint(parked["question_id"]), fmt.Sprint(answered["decision_id"]), "agent:orchestrator", commit} {
		if rows.err != nil || !strings.Contains(rows.stdout, value) {
			t.Fatalf("answer policy binding missing %q: %#v", value, rows)
		}
	}

	// Revocation governs new answers, while the old receipt and its replay
	// remain tied to the authority that existed when it was written.
	path := filepath.Join(f.workspace, ".fid.toml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(raw), "orchestrators=['agent:orchestrator']", "orchestrators=[]", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/main", policyCommit(t, f.workspace))
	if got := f.run("rebuild"); got.err != nil {
		t.Fatalf("rebuild: %#v", got)
	}
	if replay := f.run(args...); replay.err != nil || replay.stdout != first.stdout {
		t.Fatalf("answer retry after rebuild: %#v", replay)
	}
	assertAnswerViews(t, f, task, want)
	resumed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:claude-builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if !reflect.DeepEqual(resumed["answer"], want) {
		t.Fatalf("builder context lost answer actor: %v", resumed)
	}
	hold = resumed["hold"].(map[string]any)["id"].(string)
	second := parkWaiting(t, f, hold, "Include timeouts?", "waiting-2")
	assertWaitingStatus(t, f, task)
	assertJSONFailureCode(t, f.run("--json", "answer", task, "Yes", "--actor", "agent:orchestrator").stderr, "task.answer", "authority-denied")
	human, _ := lifecycleResult(t, f.run("--json", "answer", task, "Yes", "--actor", "human:mark"), "task.answer")
	assertAnswerViews(t, f, task, map[string]any{"question_id": second["question_id"], "question": "Include timeouts?", "text": "Yes", "decision_id": human["decision_id"], "actor": "human:mark"})

	decisionRows := "SELECT * FROM person_decisions ORDER BY id"
	decisions := f.run("sql", decisionRows)
	if got := f.run("rebuild"); got.err != nil {
		t.Fatalf("mixed-answer rebuild: %#v", got)
	}
	if rebuilt := f.run("sql", decisionRows); decisions.err != nil || rebuilt.err != nil || rebuilt.stdout != decisions.stdout {
		t.Fatalf("decision history changed after rebuild: before=%#v after=%#v", decisions, rebuilt)
	}
	archive := filepath.Join(t.TempDir(), "answers.zip")
	if got := f.run("export", "create", archive); got.err != nil {
		t.Fatalf("export: %#v", got)
	}
	if got := f.run("--json", "export", "validate", archive); got.err != nil {
		t.Fatalf("validate: %#v", got)
	}
}

func assertAnswerViews(t *testing.T, f *statusFixture, task string, want map[string]any) {
	t.Helper()
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	history := shown["questions"].([]any)
	if got := history[len(history)-1].(map[string]any)["answer"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("show answer = %v, want %v", got, want)
	}
	status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
	row := status["in_progress"].(map[string]any)["tasks"].([]any)[0].(map[string]any)
	if row["id"] != task || !reflect.DeepEqual(row["answer"], want) {
		t.Fatalf("status task = %v, want answer %v", row, want)
	}
	for _, item := range status["needs_you"].([]any) {
		if item.(map[string]any)["kind"] == "waiting-for-you" {
			t.Fatalf("status still asks for an answer: %v", item)
		}
	}
	next, _ := lifecycleResult(t, f.run("--json", "next"), "next.get")
	if next["kind"] != "resume" || !reflect.DeepEqual(next["answer"], want) {
		t.Fatalf("next = %v, want answer %v", next, want)
	}
	for _, args := range [][]string{{"show", task}, {"status"}, {"next"}} {
		got := f.run(args...)
		if got.err != nil || !strings.Contains(got.stdout, want["actor"].(string)) {
			t.Fatalf("%v lacks attributed answer: %#v", args, got)
		}
		verdict := "ready to resume · answered by " + want["actor"].(string)
		if args[0] == "status" && (!strings.Contains(strings.Join(strings.Fields(got.stdout), " "), verdict) || strings.Contains(got.stdout, "waiting for you")) {
			t.Fatalf("answered task is not shown as ready to resume: %#v", got)
		}
	}
}

func assertWaitingStatus(t *testing.T, f *statusFixture, task string) {
	t.Helper()
	status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
	row := status["in_progress"].(map[string]any)["tasks"].([]any)[0].(map[string]any)
	if row["id"] != task || row["answer"] != nil {
		t.Fatalf("new question retains earlier answer: %v", row)
	}
	got := f.run("status")
	if got.err != nil || !strings.Contains(got.stdout, "waiting for you") || strings.Contains(got.stdout, "answered by") || strings.Contains(got.stdout, "ready to resume") {
		t.Fatalf("new question lacks waiting status or retains earlier attribution: %#v", got)
	}
}

func TestDelegatedAnswerStatusAttributionUntilResume(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t, true)
	task := createAcceptanceTask(t, f, "human:mark", "task", "")
	claim, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:claude-builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold := claim["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:claude-builder", "--idempotency-key", "start"), "task.start")
	parked := parkWaiting(t, f, hold, waitingQuestion, "waiting")
	answer, _ := lifecycleResult(t, f.run("--json", "answer", task, "Yes", "--actor", "agent:orchestrator"), "task.answer")
	want := map[string]any{"question_id": parked["question_id"], "question": waitingQuestion, "text": "Yes", "decision_id": answer["decision_id"], "actor": "agent:orchestrator"}
	assertAnswerViews(t, f, task, want)

	resumed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:claude-builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if resumed["kind"] != "resume" || !reflect.DeepEqual(resumed["answer"], want) {
		t.Fatalf("resume = %v", resumed)
	}
	assertStatusWithoutAnswerLabel(t, f, task, "in progress", want)

	writeBackupTestFile(t, filepath.Join(f.workspace, "notes.md"), "Implement the answer\n")
	runGitForTest(t, f.workspace, "add", "notes.md")
	runGitForTest(t, f.workspace, "commit", "-m", "Implement the answer")
	reviewHandoffTask(t, f, "handoff", task)
	assertStatusWithoutAnswerLabel(t, f, task, "in review", want)
}

func assertStatusWithoutAnswerLabel(t *testing.T, f *statusFixture, task, verdict string, want map[string]any) {
	t.Helper()
	status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
	row := status["in_progress"].(map[string]any)["tasks"].([]any)[0].(map[string]any)
	if row["id"] != task || !reflect.DeepEqual(row["answer"], want) {
		t.Errorf("%s status task = %v, want answer %v", verdict, row, want)
	}
	got := f.run("status")
	if got.err != nil || !strings.Contains(got.stdout, verdict) || strings.Contains(got.stdout, "answered by") || strings.Contains(got.stdout, "ready to resume") {
		t.Errorf("%s status should show the usual verdict without the answer label: %#v", verdict, got)
	}
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	history := shown["questions"].([]any)
	if got := history[len(history)-1].(map[string]any)["answer"]; !reflect.DeepEqual(got, want) {
		t.Errorf("%s show answer = %v, want %v", verdict, got, want)
	}
}

// The delegated right to answer is independent of the person's decision set.
func TestNamedOrchestratorCannotMakePersonDecisions(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t, true)
	task := createAcceptanceTask(t, f, "agent:builder", "task", "")
	epic := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
	lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:claude-builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	before := startEventCount(t, f.workspace)
	for _, test := range []struct {
		operation string
		args      []string
	}{
		{"task.approve", []string{"approve", task}},
		{"task.waive", []string{"waive", task, "--lane", "routine"}},
		{"task.accept", []string{"accept", task}},
		{"issue.transition", []string{"issue", "transition", task, "--to", "cancelled"}},
		{"task.takeover", []string{"takeover", task}},
		{"task.rework-allow", []string{"rework", "allow", task, "--rounds", "1"}},
		{"finding.close", []string{"finding", "close", "RND-abcdef-1"}},
		{"epic.approve", []string{"epic", "approve", epic}},
		{"epic.validation.pass", []string{"epic", "validation", "pass", epic, "V1"}},
	} {
		t.Run(test.operation, func(t *testing.T) {
			args := append([]string{"--json"}, test.args...)
			args = append(args, "--actor", "agent:orchestrator", "--reason", "A reason")
			run := f.run
			if test.operation == "epic.validation.pass" {
				run = f.runWithEpicTerminals
			}
			assertJSONFailureCode(t, run(args...).stderr, test.operation, "authority-denied")
		})
	}
	if after := startEventCount(t, f.workspace); after != before {
		t.Fatalf("person-only refusals wrote %d events", after-before)
	}
}

func TestDelegatedAnswerWithoutKeyOnUnstartedTask(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t, true)
	task := createAcceptanceTask(t, f, "human:mark", "task", "")
	claim, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:claude-builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	parked := parkWaiting(t, f, claim["hold"].(map[string]any)["id"].(string), waitingQuestion, "waiting")
	args := []string{"--json", "answer", task, "Yes", "--actor", "agent:orchestrator"}
	answer, _ := lifecycleResult(t, f.run(args...), "task.answer")
	assertJSONFailureCode(t, f.run(args...).stderr, "task.answer", "not-waiting")
	want := map[string]any{"question_id": parked["question_id"], "question": waitingQuestion, "text": "Yes", "decision_id": answer["decision_id"], "actor": "agent:orchestrator"}
	resumed, _ := lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:claude-builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
	if !reflect.DeepEqual(resumed["answer"], want) || resumed["kind"] != "resume" {
		t.Fatalf("resume = %v", resumed)
	}

	// An interruption before start releases the reservation; the answer
	// still belongs to the task and appears on the ready board, even when
	// another task goes next.
	lifecycleResult(t, f.run("--json", "park", "--hold", resumed["hold"].(map[string]any)["id"].(string), "--actor", "agent:claude-builder", "--interrupted", "--reason", "Usage limit", "--idempotency-key", "interrupt"), "hold.park")
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Urgent work", "--priority", "0", "--lane", "standard", "--actor", "human:mark", "--idempotency-key", "urgent"), "issue.create")
	urgent := created["issue"].(map[string]any)["id"]
	status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
	ready := status["ready"].(map[string]any)
	rows := ready["tasks"].([]any)
	if ready["next"] != urgent || len(rows) != 2 || rows[0].(map[string]any)["id"] != urgent || rows[0].(map[string]any)["answer"] != nil {
		t.Fatalf("unexpected ready queue: %v", ready)
	}
	row := rows[1].(map[string]any)
	if row["id"] != task || row["kept"] != nil || !reflect.DeepEqual(row["answer"], want) {
		t.Fatalf("ready row = %v, want answer %v", row, want)
	}
	if got := f.run("status"); got.err != nil || strings.Contains(got.stdout, "answered by") {
		t.Fatalf("released task shows the answer label: %#v", got)
	}
}
