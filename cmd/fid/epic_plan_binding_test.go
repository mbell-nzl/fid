package main

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func readPlanApproval(t *testing.T, f *statusFixture, epic string) epicplan.Approval {
	t.Helper()
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	a, err := epicplan.Current(q, epic)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func addPlanCriterion(t *testing.T, f *statusFixture, task, text string, ordinal int) {
	t.Helper()
	lifecycleResult(t, f.run("--json", "issue", "ac", "add", task, "--text", text, "--ordinal", strconv.Itoa(ordinal), "--actor", "agent:builder", "--idempotency-key", task+text), "issue.ac.add")
}

func TestEpicPlanCriterionChangeAfterClaim(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	task := epicDoneChild(t, f, epic, "planned")
	addPlanCriterion(t, f, task, "First requirement", 1)
	approveTestEpic(t, f, epic)
	prior := readPlanApproval(t, f, epic)
	taken := selectionNext(t, f, "agent:builder")
	hold := taken["hold"].(map[string]any)["id"].(string)
	addPlanCriterion(t, f, task, "New requirement", 2)
	a := readPlanApproval(t, f, epic)
	if a.State != "stale" {
		t.Fatalf("approval after criterion edit = %+v", a)
	}
	status := f.run("status")
	if status.err != nil || !strings.Contains(status.stdout, "plan approval is stale") || !strings.Contains(status.stdout, task) || !strings.Contains(status.stdout, "criteria") {
		t.Fatalf("status did not name the changed criteria: %#v", status)
	}
	start := []string{"--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"}
	before := startEventCount(t, f.workspace)
	refused := f.run(start...)
	assertJSONFailureCode(t, refused.stderr, "task.start", "transition-not-permitted")
	if !strings.Contains(refused.stderr, "epic-plan-current") || startEventCount(t, f.workspace) != before {
		t.Fatalf("stale start refusal = %#v", refused)
	}
	_, err := epicwork.Approve(epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Reviewed new criteria", Confirm: func(p epicplan.Plan) (bool, error) {
		cmd := newRootCommandAt(f.workspace)
		var out strings.Builder
		cmd.SetErr(&out)
		if err := writeEpicPreview(cmd, p); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"First requirement", "New requirement", task, "criteria"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("preview missing %q: %s", want, out.String())
			}
		}
		return true, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	lifecycleResult(t, f.run(start...), "task.start")
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if got := f.run("rebuild"); got.err != nil {
				t.Fatalf("rebuild = %#v", got)
			}
		}
		current := readPlanApproval(t, f, epic)
		if current.State != "current" || current.ID == prior.ID || current.Binding.Digest == prior.Binding.Digest {
			t.Fatalf("re-approved plan = %+v, prior = %+v", current, prior)
		}
	}
}

func TestEpicPlanChangesAfterApproval(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *statusFixture, string, string)
		want   string
	}{
		{"lane", func(t *testing.T, f *statusFixture, _, task string) {
			lifecycleResult(t, f.run("--json", "issue", "update", task, "--lane", "assured", "--actor", "agent:builder", "--idempotency-key", "update"), "issue.update")
		}, "stale"},
		{"new task", func(t *testing.T, f *statusFixture, epic, _ string) {
			epicDoneChild(t, f, epic, "added")
		}, "stale"},
		{"subtask", func(t *testing.T, f *statusFixture, _, task string) {
			lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "subtask", "--parent", task, "--title", "New subtask", "--actor", "human:mark", "--idempotency-key", "subtask"), "issue.create")
		}, "stale"},
		{"priority", func(t *testing.T, f *statusFixture, _, task string) {
			lifecycleResult(t, f.run("--json", "issue", "update", task, "--priority", "1", "--actor", "human:mark", "--idempotency-key", "priority"), "issue.update")
		}, "stale"},
		{"blocking link", func(t *testing.T, f *statusFixture, epic, task string) {
			linkPlanBlocker(t, f, task, epic)
		}, "stale"},
		{"display edits", func(t *testing.T, f *statusFixture, _, task string) {
			lifecycleResult(t, f.run("--json", "issue", "update", task, "--title", "Renamed", "--summary", "Updated wording", "--actor", "human:mark", "--idempotency-key", "update"), "issue.update")
		}, "current"},
		{"cancelled", func(t *testing.T, f *statusFixture, _, task string) {
			lifecycleResult(t, f.run("--json", "issue", "transition", task, "--to", "cancelled", "--actor", "human:mark", "--reason", "No longer needed"), "issue.transition")
		}, "current"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic := newEpicCancellationFixture(t)
			f.clock = time.Now
			task := epicDoneChild(t, f, epic, "planned")
			approveTestEpic(t, f, epic)
			tc.change(t, f, epic, task)
			if got := readPlanApproval(t, f, epic); got.State != tc.want {
				t.Fatalf("approval = %+v, want %s", got, tc.want)
			}
		})
	}
}

func linkPlanBlocker(t *testing.T, f *statusFixture, blocker, target string) {
	t.Helper()
	lifecycleResult(t, f.run("--json", "link", "add", blocker, "blocks", target, "--from-type", "issue", "--to-type", "issue", "--actor", "agent:builder", "--idempotency-key", blocker+target), "link.add")
}

func TestEpicPlanDiscoveredBlockerBinding(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	target := epicDoneChild(t, f, epic, "target")
	approveTestEpic(t, f, epic)
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Discovered", "--lane", "standard", "--epic", epic, "--actor", "agent:builder", "--idempotency-key", "blocker"), "issue.create")
	blocker := created["issue"].(map[string]any)["id"].(string)
	addPlanCriterion(t, f, blocker, "Solve the blocker", 1)
	linkPlanBlocker(t, f, blocker, target)
	if got := readPlanApproval(t, f, epic); got.State != "current" {
		t.Fatalf("new blocker lapsed plan: %+v", got)
	}
	lifecycleResult(t, f.run("--json", "issue", "transition", target, "--to", "cancelled", "--actor", "human:mark", "--reason", "No longer needed"), "issue.transition")
	next, _ := lifecycleResult(t, f.run("--json", "next", "--epic", epic), "next.get")
	if next["kind"] != "new" || next["task"].(map[string]any)["id"] != blocker {
		t.Fatalf("closing the target revoked the exception: %v", next)
	}
	lifecycleResult(t, f.run("--json", "issue", "transition", blocker, "--to", "cancelled", "--actor", "human:mark", "--reason", "No longer needed"), "issue.transition")
	if got := readPlanApproval(t, f, epic); got.State != "current" {
		t.Fatalf("closed blocker/target lapsed plan: %+v", got)
	}
	if got := f.run("rebuild"); got.err != nil {
		t.Fatalf("rebuild = %#v", got)
	}
	if got := readPlanApproval(t, f, epic); got.State != "current" {
		t.Fatalf("replayed blocker lapsed plan: %+v", got)
	}
}

func TestEpicPlanDiscoveredBlockerLaterEdit(t *testing.T) {
	t.Parallel()
	f, epic, task, _ := discoveredBlockerFixture(t)
	addPlanCriterion(t, f, task, "Added after the blocker was linked", 1)
	if got := readPlanApproval(t, f, epic); got.State != "stale" {
		t.Fatalf("blocker edit was excused: %+v", got)
	}
}

func TestEpicPlanStaleAfterLastTaskCloses(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	task := epicDoneChild(t, f, epic, "planned")
	approveTestEpic(t, f, epic)
	addPlanCriterion(t, f, task, "New criterion", 1)
	lifecycleResult(t, f.run("--json", "issue", "transition", task, "--to", "cancelled", "--actor", "human:mark", "--reason", "Not needed"), "issue.transition")
	got := f.run("status")
	if got.err != nil || !strings.Contains(got.stdout, "plan approval is stale") || !strings.Contains(got.stdout, task) || !strings.Contains(got.stdout, "criteria") {
		t.Fatalf("status omitted stale closed task: %#v", got)
	}
	if strings.Contains(got.stdout, "ready to close") {
		t.Fatalf("stale plan offered for closure: %s", got.stdout)
	}
	if got := f.run("--json", "done", epic, "--actor", "human:mark", "--reason", "Finished"); got.err == nil {
		t.Fatal("closed epic with stale plan")
	}
}

func TestEpicPlanSequentialPriorityDoesNotChangePlan(t *testing.T) {
	t.Parallel()
	f := newLifecycleFixture(t)
	f.clock = time.Now
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Sequential", "--scheduling", "sequential", "--actor", "human:mark", "--idempotency-key", "epic"), "issue.create")
	epic := created["issue"].(map[string]any)["id"].(string)
	created, _ = lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "First", "--epic", epic, "--sequence", "1", "--lane", "routine", "--actor", "human:mark", "--idempotency-key", "first"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	approveTestEpic(t, f, epic)
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--priority", "1", "--actor", "human:mark", "--idempotency-key", "priority"), "issue.update")
	if got := readPlanApproval(t, f, epic); got.State != "current" {
		t.Fatalf("priority changed a sequential plan: %+v", got)
	}
}

func TestEpicPlanPriorityChange(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "First", "--epic", epic, "--priority", "3", "--lane", "routine", "--actor", "human:mark", "--idempotency-key", "first"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Second", "--epic", epic, "--priority", "2", "--lane", "routine", "--actor", "human:mark", "--idempotency-key", "second"), "issue.create")
	approveTestEpic(t, f, epic)
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--priority", "1", "--actor", "human:mark", "--idempotency-key", "priority"), "issue.update")
	assertPlanChangeAndReapprove(t, f, epic, task+" priority changed", "Priority 1")
}

func TestEpicPlanSequenceChange(t *testing.T) {
	t.Parallel()
	f := newLifecycleFixture(t)
	f.clock = time.Now
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Sequential", "--scheduling", "sequential", "--actor", "human:mark", "--idempotency-key", "epic"), "issue.create")
	epic := created["issue"].(map[string]any)["id"].(string)
	created, _ = lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "First", "--epic", epic, "--sequence", "1", "--lane", "routine", "--actor", "human:mark", "--idempotency-key", "first"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Second", "--epic", epic, "--sequence", "2", "--lane", "routine", "--actor", "human:mark", "--idempotency-key", "second"), "issue.create")
	created, _ = lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Temporary destination", "--scheduling", "prioritised", "--actor", "human:mark", "--idempotency-key", "destination"), "issue.create")
	destination := created["issue"].(map[string]any)["id"].(string)
	approveTestEpic(t, f, epic)
	lifecycleResult(t, f.run("--json", "issue", "move", task, "--epic", destination, "--actor", "human:mark", "--reason", "Move temporarily", "--idempotency-key", "out"), "issue.move")
	lifecycleResult(t, f.run("--json", "issue", "move", task, "--epic", epic, "--sequence", "3", "--actor", "human:mark", "--reason", "Reorder", "--idempotency-key", "back"), "issue.move")
	assertPlanChangeAndReapprove(t, f, epic, task+" sequence changed", "Sequence 3")
}

func assertPlanChangeAndReapprove(t *testing.T, f *statusFixture, epic, change, previewText string) {
	t.Helper()
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if got := f.run("rebuild"); got.err != nil {
				t.Fatalf("rebuild = %#v", got)
			}
		}
		a := readPlanApproval(t, f, epic)
		if a.State != "stale" || len(a.Changes) != 1 || a.Changes[0] != change {
			t.Fatalf("plan change = %+v, want %q", a, change)
		}
		status := f.run("status")
		if status.err != nil || !strings.Contains(status.stdout, "plan approval is stale") || !strings.Contains(status.stdout, change) {
			t.Fatalf("status missed plan change: %#v", status)
		}
	}
	_, err := epicwork.Approve(epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Reviewed changed plan", Confirm: func(p epicplan.Plan) (bool, error) {
		cmd := newRootCommandAt(f.workspace)
		var out strings.Builder
		cmd.SetErr(&out)
		if err := writeEpicPreview(cmd, p); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{change, previewText} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("preview missing %q: %s", want, out.String())
			}
		}
		return true, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if a := readPlanApproval(t, f, epic); a.State != "current" {
		t.Fatalf("plan after reapproval = %+v", a)
	}
}

func TestEpicPlanApprovedTaskCannotBecomeException(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	target := epicDoneChild(t, f, epic, "target")
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Planned agent task", "--epic", epic, "--lane", "standard", "--actor", "agent:builder", "--idempotency-key", "agent"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	approveTestEpic(t, f, epic)
	addPlanCriterion(t, f, task, "A changed criterion", 1)
	linkPlanBlocker(t, f, task, target)
	if got := readPlanApproval(t, f, epic); got.State != "stale" || !strings.Contains(strings.Join(got.Changes, " "), task+" criteria") {
		t.Fatalf("edit to approved task was excused: %+v", got)
	}
}

func TestEpicPlanLaneRaiseSurvivesReplay(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	task := epicDoneChild(t, f, epic, "planned")
	approveTestEpic(t, f, epic)
	approved := readPlanApproval(t, f, epic)
	taken := selectionNext(t, f, "agent:builder")
	hold := taken["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	runGitForTest(t, f.workspace, "checkout", "-b", "lane-raise")
	writeBackupTestFile(t, filepath.Join(f.workspace, "code.go"), "package fixture\n")
	runGitForTest(t, f.workspace, "add", ".")
	runGitForTest(t, f.workspace, "commit", "-m", "Standard change")
	lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "check"), "check.execute")
	reviewHandoffTask(t, f, "handoff", task)
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if got := f.run("rebuild"); got.err != nil {
				t.Fatalf("rebuild = %#v", got)
			}
		}
		shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
		if lane := shown["issue"].(map[string]any)["lane"]; lane != "standard" {
			t.Fatalf("fixture expected automatic lane raise, lane=%v", lane)
		}
		preview := f.runWithEpicTerminals("epic", "approve", epic, "--actor", "human:mark", "--reason", "Inspect planned lane")
		if preview.err != nil || preview.stdout != "" || !strings.Contains(preview.stderr, task+"  [routine]") || !strings.Contains(preview.stderr, "Epic approval cancelled; nothing recorded") {
			t.Fatalf("cancelled preview must show the approved routine lane (rebuild=%t): %#v", rebuild, preview)
		}
		got := readPlanApproval(t, f, epic)
		if got.State != "current" || got.ID != approved.ID || got.Binding.Digest != approved.Binding.Digest {
			t.Fatalf("lane raise invalidated approved plan: %+v", got)
		}
	}
	lifecycleResult(t, f.run("--json", "issue", "update", task, "--lane", "assured", "--actor", "agent:builder", "--idempotency-key", "explicit-lane"), "issue.update")
	assertPlanChangeAndReapprove(t, f, epic, task+" planned lane changed", "[ASSURED]")
}

func TestEpicPlanBlockerCannotRenewException(t *testing.T) {
	t.Parallel()
	f, epic, blocker, hold := discoveredBlockerFixture(t)
	a := readPlanApproval(t, f, epic)
	target := a.Binding.Snapshot.Tasks[0].ID
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	addPlanCriterion(t, f, blocker, "New criterion", 1)
	lifecycleResult(t, f.run("--json", "link", "remove", blocker, "blocks", target, "--from-type", "issue", "--to-type", "issue", "--actor", "agent:builder", "--idempotency-key", "remove"), "link.remove")
	lifecycleResult(t, f.run("--json", "link", "add", blocker, "blocks", target, "--from-type", "issue", "--to-type", "issue", "--actor", "agent:builder", "--idempotency-key", "relink"), "link.add")
	if got := readPlanApproval(t, f, epic); got.State != "stale" || !strings.Contains(strings.Join(got.Changes, " "), blocker+" criteria") {
		t.Fatalf("relink renewed the exception: %+v", got)
	}
	next := selectionNext(t, f, "agent:builder")
	if next["kind"] != "resume" || next["task"].(map[string]any)["id"] != blocker {
		t.Fatalf("started blocker stranded by edit: %v", next)
	}
}

func TestEpicPlanMovedInOldTaskCannotBecomeException(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	target := epicDoneChild(t, f, epic, "target")
	source, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--scheduling", "prioritised", "--title", "Source", "--actor", "human:mark", "--idempotency-key", "source"), "issue.create")
	sourceID := source["issue"].(map[string]any)["id"].(string)
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Older task", "--epic", sourceID, "--lane", "standard", "--actor", "agent:builder", "--idempotency-key", "older"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	approveTestEpic(t, f, epic)
	lifecycleResult(t, f.run("--json", "issue", "move", task, "--epic", epic, "--actor", "human:mark", "--reason", "Move older work", "--idempotency-key", "move"), "issue.move")
	linkPlanBlocker(t, f, task, target)
	for _, rebuild := range []bool{false, true} {
		if rebuild {
			if got := f.run("rebuild"); got.err != nil {
				t.Fatalf("rebuild = %#v", got)
			}
		}
		if got := readPlanApproval(t, f, epic); got.State != "stale" {
			t.Fatalf("older moved-in task was excused: %+v", got)
		}
	}
}

func TestEpicPlanSubtaskCriterionChange(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	task := epicDoneChild(t, f, epic, "parent")
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "subtask", "--parent", task, "--title", "Subtask", "--actor", "agent:builder", "--idempotency-key", "subtask"), "issue.create")
	subtask := created["issue"].(map[string]any)["id"].(string)
	approveTestEpic(t, f, epic)
	addPlanCriterion(t, f, subtask, "Subtask's new requirement", 1)
	if a := readPlanApproval(t, f, epic); a.State != "stale" || !strings.Contains(strings.Join(a.Changes, " "), subtask+" criteria") {
		t.Fatalf("subtask edit did not lapse plan: %+v", a)
	}
}

func TestEpicPlanMovedClaimRequiresDestinationApproval(t *testing.T) {
	t.Parallel()
	f, source := newEpicCancellationFixture(t)
	f.clock = time.Now
	task := epicDoneChild(t, f, source, "planned")
	approveTestEpic(t, f, source)
	taken := selectionNext(t, f, "agent:builder")
	hold := taken["hold"].(map[string]any)["id"].(string)
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Destination", "--scheduling", "prioritised", "--actor", "human:mark", "--idempotency-key", "destination"), "issue.create")
	destination := created["issue"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "issue", "move", task, "--epic", destination, "--actor", "human:mark", "--reason", "Move claimed work", "--idempotency-key", "move"), "issue.move")
	start := []string{"--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"}
	before := startEventCount(t, f.workspace)
	refused := f.run(start...)
	if refused.err == nil {
		t.Fatalf("started task in unapproved destination: %s", refused.stdout)
	}
	assertJSONFailureCode(t, refused.stderr, "task.start", "transition-not-permitted")
	if !strings.Contains(refused.stderr, destination) || !strings.Contains(refused.stderr, "epic-plan-current") || startEventCount(t, f.workspace) != before {
		t.Fatalf("missing plan refusal = %#v", refused)
	}
	approveTestEpic(t, f, destination)
	started, _ := lifecycleResult(t, f.run(start...), "task.start")
	if started["status"] != "in_progress" || started["task_id"] != task {
		t.Fatalf("start after destination approval = %v", started)
	}
	addPlanCriterion(t, f, task, "Changed after starting", 1)
	start[len(start)-1] = "resume"
	before = startEventCount(t, f.workspace)
	resumed, event := lifecycleResult(t, f.run(start...), "task.start")
	if resumed["status"] != "in_progress" || event != nil || startEventCount(t, f.workspace) != before {
		t.Fatalf("started work did not resume under stale approval: %v, %v", resumed, event)
	}
}

func TestEpicPlanExternalBlockerChange(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	epicDoneChild(t, f, epic, "planned")
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "External blocker", "--lane", "routine", "--actor", "human:mark", "--idempotency-key", "external"), "issue.create")
	blocker := created["issue"].(map[string]any)["id"].(string)
	approveTestEpic(t, f, epic)
	linkPlanBlocker(t, f, blocker, epic)
	if a := readPlanApproval(t, f, epic); a.State != "stale" {
		t.Fatalf("external blocker did not lapse approval: %+v", a)
	}
	status := f.run("status")
	if status.err != nil || !strings.Contains(status.stdout, "plan approval is stale") || !strings.Contains(status.stdout, "epic blockers changed") {
		t.Fatalf("status did not name the epic blocker change: %#v", status)
	}
	_, err := epicwork.Approve(epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Reviewed external blocker", Confirm: func(p epicplan.Plan) (bool, error) {
		cmd := newRootCommandAt(f.workspace)
		var out strings.Builder
		cmd.SetErr(&out)
		if err := writeEpicPreview(cmd, p); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"epic blockers changed", "Epic blocked by " + blocker} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("preview missing %q: %s", want, out.String())
			}
		}
		return true, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if a := readPlanApproval(t, f, epic); a.State != "current" {
		t.Fatalf("blocker plan after reapproval = %+v", a)
	}
}

func TestEpicPlanMemberBlockingLinksChange(t *testing.T) {
	t.Parallel()
	for _, direction := range []string{"incoming", "outgoing"} {
		t.Run(direction, func(t *testing.T) {
			t.Parallel()
			f, epic := newEpicCancellationFixture(t)
			f.clock = time.Now
			member := epicDoneChild(t, f, epic, "planned")
			created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "External task", "--lane", "routine", "--actor", "human:mark", "--idempotency-key", "external"), "issue.create")
			external := created["issue"].(map[string]any)["id"].(string)
			approveTestEpic(t, f, epic)
			from, to := external, member
			linkText := "Blocked by " + external
			if direction == "outgoing" {
				from, to = member, external
				linkText = "Blocks " + external
			}
			linkPlanBlocker(t, f, from, to)
			change := member + " blocking links changed"
			if a := readPlanApproval(t, f, epic); a.State != "stale" || len(a.Changes) != 1 || a.Changes[0] != change {
				t.Fatalf("member blocking link change = %+v", a)
			}
			status := f.run("status")
			if status.err != nil || !strings.Contains(status.stdout, "plan approval is stale") || !strings.Contains(status.stdout, change) {
				t.Fatalf("status did not name the changed member link: %#v", status)
			}
			_, err := epicwork.Approve(epicwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Reviewed member blocking link", Confirm: func(p epicplan.Plan) (bool, error) {
				cmd := newRootCommandAt(f.workspace)
				var out strings.Builder
				cmd.SetErr(&out)
				if err := writeEpicPreview(cmd, p); err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{change, linkText} {
					if !strings.Contains(out.String(), want) {
						t.Fatalf("preview missing %q: %s", want, out.String())
					}
				}
				return true, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			if a := readPlanApproval(t, f, epic); a.State != "current" {
				t.Fatalf("member blocking link after reapproval = %+v", a)
			}
		})
	}
}
