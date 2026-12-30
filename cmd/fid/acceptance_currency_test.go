package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func acceptDecision(t *testing.T, f *statusFixture, task string) string {
	t.Helper()
	fields, _ := lifecycleResult(t, f.run("--json", "accept", task, "--actor", "human:mark"), "task.accept")
	return fields["decisions"].([]any)[0].(map[string]any)["decision_id"].(string)
}

func assertAcceptanceLapsed(t *testing.T, f *statusFixture, task string, criteria ...string) {
	t.Helper()
	before := startEventCount(t, f.workspace)
	for _, actor := range []string{"", "agent:builder"} {
		got := selectionNext(t, f, actor)
		if got["kind"] != "none" || got["hold"] != nil {
			t.Fatalf("served work after acceptance lapsed: %v", got)
		}
		found := false
		for _, raw := range got["queue"].([]any) {
			entry := raw.(map[string]any)
			found = found || entry["id"] == task && entry["reason"] == "not-accepted"
		}
		if !found {
			t.Fatalf("no acceptance reason for %s: %v", task, got)
		}
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("claim appended an Event for work whose acceptance lapsed")
	}
	item := selectionItem(t, f, "accept")
	listed, _ := lifecycleResult(t, f.run("--json", "issue", "ac", "list", task), "issue.ac.list")
	var ids []string
	for _, raw := range listed["acceptance_criteria"].([]any) {
		criterion := raw.(map[string]any)
		if slices.Contains(criteria, criterion["text"].(string)) {
			ids = append(ids, criterion["id"].(string))
		}
	}
	if len(ids) != len(criteria) {
		t.Fatalf("criteria IDs = %v, want one per changed criterion", ids)
	}
	wantParts := append([]string{task, "fid accept " + task, "accept it again"}, criteria...)
	wantParts = append(wantParts, ids...)
	for _, want := range wantParts {
		if !strings.Contains(fmt.Sprint(item), want) {
			t.Fatalf("acceptance item missing %q: %v", want, item)
		}
	}
	if strings.Contains(fmt.Sprint(item["summary"]), "Original requirement") {
		t.Fatalf("unchanged criterion named as changed: %v", item)
	}
	human := f.run("status")
	normalized := strings.Join(strings.Fields(human.stdout), " ")
	for _, want := range wantParts {
		if human.err != nil || !strings.Contains(normalized, want) {
			t.Fatalf("text status missing %q: %#v", want, human)
		}
	}
}

func TestSingleAcceptanceLapsesBeforeClaimAndReplays(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, time.Hour)
	f.clock = time.Now
	task := createAcceptanceTask(t, f, "agent:orchestrator", "task", "")
	addPlanCriterion(t, f, task, "Original requirement", 2)
	// An initial unsuccessful claim can capture policy without taking a hold.
	if got := selectionNext(t, f, "agent:builder"); got["kind"] != "none" {
		t.Fatal(got)
	}
	first := acceptDecision(t, f, task)
	if got := selectionNext(t, f, ""); got["kind"] != "new" {
		t.Fatal(got)
	}
	// A lower ordinal added later must lapse the decision too.
	addPlanCriterion(t, f, task, "New first requirement", 1)
	addPlanCriterion(t, f, task, "Another new requirement", 3)
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
				t.Fatal(err)
			}
		}
		assertAcceptanceLapsed(t, f, task, "New first requirement", "Another new requirement")
	}
	second := acceptDecision(t, f, task)
	if first == second {
		t.Fatal("acceptance of changed criteria reused the original decision")
	}
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
				t.Fatal(err)
			}
		}
		before := startEventCount(t, f.workspace)
		if got := acceptDecision(t, f, task); got != second || startEventCount(t, f.workspace) != before {
			t.Fatalf("repeat acceptance = %s, want %s without writing", got, second)
		}
		if item := selectionItem(t, f, "accept"); item != nil {
			t.Fatal(item)
		}
		if got := selectionNext(t, f, ""); got["kind"] != "new" || got["task"].(map[string]any)["id"] != task {
			t.Fatal(got)
		}
	}
	addPlanCriterion(t, f, task, "Third round requirement", 4)
	assertAcceptanceLapsed(t, f, task, "Third round requirement")
	item := selectionItem(t, f, "accept")
	if strings.Contains(fmt.Sprint(item), "New first requirement") || strings.Contains(fmt.Sprint(item), "Another new requirement") {
		t.Fatalf("criteria covered by the second decision still named as changed: %v", item)
	}
	third := acceptDecision(t, f, task)
	if third == first || third == second {
		t.Fatal("third acceptance reused a prior decision")
	}
	if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
	assertAcceptanceHistory(t, f, task, first, second, third)
	if got := selectionNext(t, f, "agent:builder"); got["kind"] != "new" || got["hold"] == nil {
		t.Fatal(got)
	}
}

func assertAcceptanceHistory(t *testing.T, f *statusFixture, task string, want ...string) {
	t.Helper()
	history := f.run("sql", "SELECT id FROM person_decisions WHERE kind='accept' AND subject_id='"+task+"' ORDER BY rowid")
	var rows []map[string]string
	if history.err != nil || json.Unmarshal([]byte(history.stdout), &rows) != nil {
		t.Fatalf("read acceptance history: %#v", history)
	}
	var ids []string
	for _, row := range rows {
		ids = append(ids, row["id"])
	}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("acceptance history = %v, want %v", ids, want)
	}
}

func TestSingleAcceptanceLapsesBetweenClaimAndStart(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, time.Hour)
	f.clock = time.Now
	task := createAcceptanceTask(t, f, "agent:orchestrator", "task", "")
	first := acceptDecision(t, f, task)
	taken := selectionNext(t, f, "agent:builder")
	hold := taken["hold"].(map[string]any)["id"].(string)
	createAcceptanceTask(t, f, "human:mark", "task", "")
	addPlanCriterion(t, f, task, "A requirement added during the hold", 1)
	start := []string{"--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"}
	before := startEventCount(t, f.workspace)
	refused := f.run(start...)
	assertJSONFailureCode(t, refused.stderr, "task.start", "transition-not-permitted")
	if !strings.Contains(refused.stderr, "task-accepted") || startEventCount(t, f.workspace) != before {
		t.Fatalf("start refusal = %#v", refused)
	}
	refused = f.run("--json", "takeover", task, "--actor", "human:mark", "--reason", "Take the held task")
	assertJSONFailureCode(t, refused.stderr, "task.takeover", "transition-not-permitted")
	if !strings.Contains(refused.stderr, "task-accepted") || startEventCount(t, f.workspace) != before {
		t.Fatalf("takeover refusal = %#v", refused)
	}
	assertAcceptanceLapsed(t, f, task, "A requirement added during the hold")
	if second := acceptDecision(t, f, task); first == second {
		t.Fatal("re-acceptance reused the old decision")
	}
	resumed := selectionNext(t, f, "agent:builder")
	if resumed["kind"] != "resume" || resumed["hold"].(map[string]any)["id"] != hold {
		t.Fatalf("re-acceptance did not preserve the hold: %v", resumed)
	}
	started, _ := lifecycleResult(t, f.run(start...), "task.start")
	if started["status"] != "in_progress" {
		t.Fatal(started)
	}
}

func TestSingleSubtaskAcceptanceLapsesBeforeStart(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, time.Hour)
	f.clock = time.Now
	parent := createAcceptanceTask(t, f, "human:mark", "task", "")
	subtask := createAcceptanceTask(t, f, "agent:orchestrator", "subtask", parent)
	first := acceptDecision(t, f, subtask)
	addPlanCriterion(t, f, subtask, "New subtask criterion", 1)
	start := []string{"--json", "issue", "transition", subtask, "--to", "in_progress", "--actor", "agent:builder", "--idempotency-key", "subtask-start"}
	before := startEventCount(t, f.workspace)
	refused := f.run(start...)
	assertJSONFailureCode(t, refused.stderr, "issue.transition", "transition-not-permitted")
	if !strings.Contains(refused.stderr, "task-accepted") || startEventCount(t, f.workspace) != before {
		t.Fatalf("subtask start refusal = %#v", refused)
	}
	if item := selectionItem(t, f, "accept"); !strings.Contains(fmt.Sprint(item), "New subtask criterion") {
		t.Fatal(item)
	}
	if second := acceptDecision(t, f, subtask); first == second {
		t.Fatal("re-acceptance reused the original subtask decision")
	}
	lifecycleResult(t, f.run(start...), "issue.transition")
}

func TestSingleAcceptanceSurvivesOtherEditsAndStartedWork(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, time.Hour)
	f.clock = time.Now
	task := createAcceptanceTask(t, f, "agent:orchestrator", "task", "")
	addPlanCriterion(t, f, task, "Original requirement", 1)
	first := acceptDecision(t, f, task)
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--title", "Renamed", "--summary", "Changed summary", "--priority", "2", "--actor", "agent:orchestrator", "--idempotency-key", "edit"), "issue.update")
	lifecycleResult(t, f.run("--json", "label", "add", "api", "--actor", "human:mark", "--idempotency-key", "label"), "label.add")
	lifecycleResult(t, f.run("--json", "issue", "label", "add", task, "api", "--actor", "agent:orchestrator", "--idempotency-key", "apply-label"), "issue.label.add")
	before := startEventCount(t, f.workspace)
	if got := acceptDecision(t, f, task); got != first || startEventCount(t, f.workspace) != before {
		t.Fatalf("non-criterion edits lapsed acceptance: %s", got)
	}
	taken := selectionNext(t, f, "agent:builder")
	hold := taken["hold"].(map[string]any)["id"].(string)
	start := []string{"--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"}
	lifecycleResult(t, f.run(start...), "task.start")
	addPlanCriterion(t, f, task, "Criterion added after start", 2)
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
				t.Fatal(err)
			}
		}
		if item := selectionItem(t, f, "accept"); item != nil {
			t.Fatal(item)
		}
		if got := selectionNext(t, f, "agent:builder"); got["kind"] != "resume" || got["hold"].(map[string]any)["id"] != hold {
			t.Fatalf("started task no longer served: %v", got)
		}
		before = startEventCount(t, f.workspace)
		if got := acceptDecision(t, f, task); got != first || startEventCount(t, f.workspace) != before {
			t.Fatalf("started acceptance = %s, want %s without writing", got, first)
		}
		lifecycleResult(t, f.run(start...), "task.start")
	}
	assertAcceptanceHistory(t, f, task, first)
}

func TestCurrentEpicApprovalCoversLapsedSingleAcceptance(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	fields, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--title", "Agent task", "--lane", "standard", "--actor", "agent:orchestrator", "--idempotency-key", "create-task"), "issue.create")
	task := fields["issue"].(map[string]any)["id"].(string)
	first := acceptDecision(t, f, task)
	approveTestEpic(t, f, epic)
	taken := selectionNext(t, f, "agent:builder")
	hold := taken["hold"].(map[string]any)["id"].(string)
	addPlanCriterion(t, f, task, "New criterion for the epic", 1)
	assertAcceptanceLapsed(t, f, task, "New criterion for the epic")
	approveTestEpic(t, f, epic)
	approval := readPlanApproval(t, f, epic)
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
				t.Fatal(err)
			}
		}
		if item := selectionItem(t, f, "accept"); item != nil {
			t.Fatal(item)
		}
		before := startEventCount(t, f.workspace)
		if got := acceptDecision(t, f, task); got != approval.ID || startEventCount(t, f.workspace) != before {
			t.Fatalf("epic plan did not cover acceptance: %s, want %s", got, approval.ID)
		}
		assertAcceptanceHistory(t, f, task, first)
		if got := selectionNext(t, f, "agent:builder"); got["kind"] != "resume" || got["hold"].(map[string]any)["id"] != hold {
			t.Fatalf("current plan did not restore the claimed task: %v", got)
		}
	}
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	assertStartedAcceptance(t, f, task, approval.ID)
	addPlanCriterion(t, f, task, "Criterion added after the epic task started", 2)
	assertStartedAcceptance(t, f, task, approval.ID)
	approveTestEpic(t, f, epic)
	assertStartedAcceptance(t, f, task, approval.ID)
	assertAcceptanceHistory(t, f, task, first)
}

func TestEpicTaskKeepsIndividualAcceptanceWhenCriteriaFirstChangeAfterStart(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	fields, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--title", "Agent task", "--lane", "standard", "--actor", "agent:orchestrator", "--idempotency-key", "create-task"), "issue.create")
	task := fields["issue"].(map[string]any)["id"].(string)
	first := acceptDecision(t, f, task)
	approveTestEpic(t, f, epic)
	taken := selectionNext(t, f, "agent:builder")
	hold := taken["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	addPlanCriterion(t, f, task, "First change after start", 1)
	assertStartedAcceptance(t, f, task, first)
	approveTestEpic(t, f, epic)
	assertStartedAcceptance(t, f, task, first)
	assertAcceptanceHistory(t, f, task, first)
}

func assertStartedAcceptance(t *testing.T, f *statusFixture, task, decision string) {
	t.Helper()
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
				t.Fatal(err)
			}
		}
		before := startEventCount(t, f.workspace)
		if got := acceptDecision(t, f, task); got != decision || startEventCount(t, f.workspace) != before {
			t.Fatalf("started acceptance = %s, want %s without writing", got, decision)
		}
		if item := selectionItem(t, f, "accept"); item != nil {
			t.Fatalf("started task still needs acceptance: %v", item)
		}
	}
}

func TestHumanCreatedTaskRemainsAcceptedAfterCriterionChange(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, time.Hour)
	f.clock = time.Now
	task := createAcceptanceTask(t, f, "human:mark", "task", "")
	first := acceptDecision(t, f, task)
	addPlanCriterion(t, f, task, "Human task criterion", 1)
	if got := acceptDecision(t, f, task); got != first {
		t.Fatalf("person-created work required another decision: %s", got)
	}
	if item := selectionItem(t, f, "accept"); item != nil {
		t.Fatal(item)
	}
	taken := selectionNext(t, f, "agent:builder")
	if taken["kind"] != "new" || taken["task"].(map[string]any)["id"] != task {
		t.Fatal(taken)
	}
}

func TestCurrentEpicApprovalCoversLapsedSubtaskAcceptance(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	parent := epicDoneChild(t, f, epic, "parent")
	subtask := createAcceptanceTask(t, f, "agent:orchestrator", "subtask", parent)
	first := acceptDecision(t, f, subtask)
	approveTestEpic(t, f, epic)
	addPlanCriterion(t, f, subtask, "Changed subtask criterion", 1)
	start := []string{"--json", "issue", "transition", subtask, "--to", "in_progress", "--actor", "agent:builder", "--idempotency-key", "subtask-start"}
	refused := f.run(start...)
	assertJSONFailureCode(t, refused.stderr, "issue.transition", "transition-not-permitted")
	if item := selectionItem(t, f, "accept"); !strings.Contains(fmt.Sprint(item), "Changed subtask criterion") {
		t.Fatal(item)
	}
	approveTestEpic(t, f, epic)
	if item := selectionItem(t, f, "accept"); item != nil {
		t.Fatal(item)
	}
	lifecycleResult(t, f.run(start...), "issue.transition")
	assertAcceptanceHistory(t, f, subtask, first)
}
