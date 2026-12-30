package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestLapsedAcceptanceSurvivesFirstBlockerLink(t *testing.T) {
	t.Parallel()
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprintf("held=%t", held), func(t *testing.T) {
			t.Parallel()
			f, epic := newEpicCancellationFixture(t)
			f.clock = time.Now
			target := epicDoneChild(t, f, epic, "target")
			// Capture policy before the refusal checks count journal Events.
			if got := selectionNext(t, f, "agent:builder"); got["kind"] != "none" {
				t.Fatal(got)
			}
			approveTestEpic(t, f, epic)
			prior := readPlanApproval(t, f, epic)
			task := createNestedPlanBlocker(t, f, epic, "blocker")
			first := acceptDecision(t, f, task)
			var start []string
			if held {
				taken, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--reason", "Reserve work"), "task.takeover")
				start = []string{"--json", "start", "--hold", taken["hold_id"].(string), "--actor", "human:mark", "--idempotency-key", "start"}
			}
			addPlanCriterion(t, f, task, "New requirement before linking", 2)
			assertAcceptanceLapsed(t, f, task, "New requirement before linking")
			linkPlanBlocker(t, f, task, target)
			for _, rebuild := range []bool{false, true} {
				if rebuild {
					if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
						t.Fatal(err)
					}
				}
				// The blocker exception restores plan currency, but the old
				// approval has never signed this task's criteria.
				if a := readPlanApproval(t, f, epic); a.State != "current" || a.ID != prior.ID || a.Binding.Snapshot.Task(task) != nil {
					t.Fatalf("expected current plan excluding the blocker: %+v", a)
				}
				assertAcceptanceLapsed(t, f, task, "New requirement before linking")
				before := startEventCount(t, f.workspace)
				refused := f.run("--json", "takeover", task, "--actor", "human:other", "--reason", "Take changed work")
				assertJSONFailureCode(t, refused.stderr, "task.takeover", "transition-not-permitted")
				if !strings.Contains(refused.stderr, "task-accepted") || startEventCount(t, f.workspace) != before {
					t.Fatalf("takeover refusal = %#v", refused)
				}
				if held {
					refused = f.run(start...)
					assertJSONFailureCode(t, refused.stderr, "task.start", "transition-not-permitted")
					if !strings.Contains(refused.stderr, "task-accepted") || startEventCount(t, f.workspace) != before {
						t.Fatalf("start refusal = %#v", refused)
					}
				}
			}
			if held {
				approveTestEpic(t, f, epic)
				approval := readPlanApproval(t, f, epic)
				before := startEventCount(t, f.workspace)
				if got := acceptDecision(t, f, task); got != approval.ID || got == prior.ID || startEventCount(t, f.workspace) != before {
					t.Fatalf("signed plan did not cover renewal: %s", got)
				}
				assertAcceptanceHistory(t, f, task, first)
			} else {
				second := acceptDecision(t, f, task)
				if second == first || second == prior.ID {
					t.Fatalf("renewal reused a prior decision: %s", second)
				}
				assertAcceptanceHistory(t, f, task, first, second)
				taken := selectionNext(t, f, "agent:builder")
				if taken["kind"] != "new" || taken["task"].(map[string]any)["id"] != task {
					t.Fatalf("renewed blocker not served: %v", taken)
				}
				start = []string{"--json", "start", "--hold", taken["hold"].(map[string]any)["id"].(string), "--actor", "agent:builder", "--idempotency-key", "start"}
			}
			if item := selectionItem(t, f, "accept"); item != nil {
				t.Fatal(item)
			}
			lifecycleResult(t, f.run(start...), "task.start")
		})
	}
}

func TestEpicApprovalPreviewRenewsLapsedSingleAcceptance(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	task := createNestedPlanBlocker(t, f, epic, "planned")
	first := acceptDecision(t, f, task)
	approveTestEpic(t, f, epic)
	args := []string{"--json", "epic", "approve", epic, "--actor", "human:mark", "--reason", "Review the plan"}
	preview := f.runWithEpicAnswer("", args...)
	if preview.err != nil || strings.Contains(preview.stderr, "will accept") || !strings.Contains(preview.stderr, task) {
		t.Fatalf("preview of current acceptance = %#v", preview)
	}
	addPlanCriterion(t, f, task, "Changed requirement", 2)
	approved := f.runWithEpicAnswer(epic+"\n", args...)
	if approved.err != nil || !strings.Contains(approved.stderr, "will accept") || !strings.Contains(approved.stderr, "Changed requirement") {
		t.Fatalf("preview omitted the acceptance renewal: %#v", approved)
	}
	approved.stderr = "" // The terminal prompt is expected on stderr.
	fields, _ := lifecycleResult(t, approved, "epic.approve")
	if fields["accepted"] != nil {
		t.Fatalf("renewal wrote first-time acceptances: %v", fields)
	}
	if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
	assertAcceptanceHistory(t, f, task, first)
	if item := selectionItem(t, f, "accept"); item != nil {
		t.Fatal(item)
	}
	preview = f.runWithEpicAnswer("", args...)
	if preview.err != nil || strings.Contains(preview.stderr, "will accept") || !strings.Contains(preview.stderr, task) {
		t.Fatalf("preview of renewed acceptance = %#v", preview)
	}
}

func TestLapsedSubtaskAcceptanceSurvivesFirstBlockerLink(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	parent := epicDoneChild(t, f, epic, "parent")
	approveTestEpic(t, f, epic)
	subtask := createAcceptanceTask(t, f, "agent:orchestrator", "subtask", parent)
	first := acceptDecision(t, f, subtask)
	addPlanCriterion(t, f, subtask, "New subtask requirement before linking", 1)
	linkPlanBlocker(t, f, subtask, parent)
	if a := readPlanApproval(t, f, epic); a.State != "current" || a.Binding.Snapshot.Task(subtask) != nil {
		t.Fatalf("expected current plan excluding the subtask: %+v", a)
	}
	start := []string{"--json", "issue", "transition", subtask, "--to", "in_progress", "--actor", "agent:builder", "--idempotency-key", "start"}
	before := startEventCount(t, f.workspace)
	refused := f.run(start...)
	assertJSONFailureCode(t, refused.stderr, "issue.transition", "transition-not-permitted")
	if !strings.Contains(refused.stderr, "task-accepted") || startEventCount(t, f.workspace) != before {
		t.Fatalf("subtask start refusal = %#v", refused)
	}
	if item := selectionItem(t, f, "accept"); !strings.Contains(fmt.Sprint(item), "New subtask requirement before linking") {
		t.Fatal(item)
	}
	if second := acceptDecision(t, f, subtask); second == first {
		t.Fatal("subtask renewal reused the old decision")
	}
	lifecycleResult(t, f.run(start...), "issue.transition")
}

func TestEpicApprovalPreviewReadsDocumentsOncePerPass(t *testing.T) { //nolint:paralleltest // Git tracing uses process-global environment.
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	var tasks []string
	for _, name := range []string{"first", "second", "third"} {
		task := createNestedPlanBlocker(t, f, epic, name)
		path := "docs/" + name + ".md"
		commitPlanDocument(t, f, path, name+" brief\n")
		lifecycleResult(t, f.run("--json", "issue", "update", task, "--spec-md", path, "--actor", "human:mark", "--idempotency-key", "brief-"+name), "issue.update")
		acceptDecision(t, f, task)
		tasks = append(tasks, task)
	}
	args := []string{"--json", "epic", "approve", epic, "--actor", "human:mark", "--reason", "Review the plan"}
	for _, phase := range []string{"initial", "renewal", "current"} {
		if phase == "renewal" {
			for _, task := range tasks {
				addPlanCriterion(t, f, task, "Changed requirement", 2)
			}
		}
		trace := filepath.Join(t.TempDir(), "git-trace")
		t.Setenv("GIT_TRACE", trace)
		result := f.runWithEpicAnswer(epic+"\n", args...)
		if result.err != nil {
			t.Fatalf("%s approval: %#v", phase, result)
		}
		log, err := os.ReadFile(trace)
		if err != nil {
			t.Fatal(err)
		}
		for _, command := range []string{"built-in: git ls-tree", "built-in: git cat-file blob"} {
			// Each document is read during preview and independently after
			// confirmation. Renewal adds no further Git document reads.
			if n := strings.Count(string(log), command); n != 2*len(tasks) {
				t.Fatalf("%s %s calls = %d, want %d", phase, command, n, 2*len(tasks))
			}
		}
		wantRenewals := 0
		if phase == "renewal" {
			wantRenewals = len(tasks)
		}
		if n := strings.Count(result.stderr, "will accept"); n != wantRenewals {
			t.Fatalf("%s renewal notices = %d, want %d: %s", phase, n, wantRenewals, result.stderr)
		}
	}
}

// Before the lapse gate existed, the start receipt could name an epic
// approval that covered a discovered blocker only through its exception.
func TestHistoricalStartedBlockerKeepsIndividualAcceptance(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	target := epicDoneChild(t, f, epic, "target")
	approveTestEpic(t, f, epic)
	task := createNestedPlanBlocker(t, f, epic, "historical-blocker")
	first := acceptDecision(t, f, task)
	taken, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:mark", "--reason", "Reserve work"), "task.takeover")
	addPlanCriterion(t, f, task, "Changed before historical start", 2)
	linkPlanBlocker(t, f, task, target)
	approval := readPlanApproval(t, f, epic)
	if approval.State != "current" || approval.Binding.Snapshot.Task(task) != nil {
		t.Fatalf("expected current plan with only an exception for the blocker: %+v", approval)
	}
	brief := &epicplan.ApprovedBrief{ApprovalID: approval.ID}
	recordHistoricalTaskStart(t, f, task, taken["hold_id"].(string), brief)
	assertStartedAcceptance(t, f, task, first)
	assertAcceptanceHistory(t, f, task, first)
}
