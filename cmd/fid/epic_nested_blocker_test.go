package main

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestEpicPlanNestedBlockers(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	target := epicDoneChild(t, f, epic, "planned")
	approveTestEpic(t, f, epic)
	approval := readPlanApproval(t, f, epic).ID

	for _, name := range []string{"b1", "b2", "b3"} {
		blocker := createNestedPlanBlocker(t, f, epic, name)
		linkPlanBlocker(t, f, blocker, target)
		assertNestedPlanNext(t, f, epic, approval, blocker)
		target = blocker
	}

	if got := f.run("rebuild"); got.err != nil {
		t.Fatalf("rebuild = %#v", got)
	}
	assertNestedPlanNext(t, f, epic, approval, target)

	assertNestedPlanNext(t, importNestedPlan(t, f), epic, approval, target)
}

func TestEpicPlanNestedBlockersCreatedOutOfOrder(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	target := epicDoneChild(t, f, epic, "planned")
	approveTestEpic(t, f, epic)
	approval := readPlanApproval(t, f, epic).ID

	// The prerequisite may have been filed first but linked second.
	b2 := createNestedPlanBlocker(t, f, epic, "b2")
	b1 := createNestedPlanBlocker(t, f, epic, "b1")
	linkPlanBlocker(t, f, b1, target)
	linkPlanBlocker(t, f, b2, b1)
	assertNestedPlanNext(t, f, epic, approval, b2)
}

func TestEpicPlanNestedBlockersLaterEdits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, field string
		edit        func(*testing.T, *statusFixture, string, string)
	}{
		{"criterion", "criteria", func(t *testing.T, f *statusFixture, blocker, _ string) {
			addPlanCriterion(t, f, blocker, "New requirement", 2)
		}},
		{"lane", "planned lane", func(t *testing.T, f *statusFixture, blocker, _ string) {
			lifecycleResult(t, f.run("--json", "issue", "update", blocker, "--lane", "assured", "--actor", "agent:builder", "--idempotency-key", "lane"), "issue.update")
		}},
		{"priority", "priority", func(t *testing.T, f *statusFixture, blocker, _ string) {
			lifecycleResult(t, f.run("--json", "issue", "update", blocker, "--priority", "1", "--actor", "human:mark", "--idempotency-key", "priority"), "issue.update")
		}},
		{"second link", "blocking links", func(t *testing.T, f *statusFixture, blocker, other string) {
			linkPlanBlocker(t, f, blocker, other)
		}},
		{"incoming external link", "blocking links", func(t *testing.T, f *statusFixture, blocker, _ string) {
			created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "External task", "--lane", "routine", "--actor", "human:mark", "--idempotency-key", "external"), "issue.create")
			external := created["issue"].(map[string]any)["id"].(string)
			linkPlanBlocker(t, f, external, blocker)
		}},
	} {
		for _, name := range []string{"b1", "b2"} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				f, epic := newEpicCancellationFixture(t)
				f.clock = time.Now
				target := epicDoneChild(t, f, epic, "planned")
				other := epicDoneChild(t, f, epic, "other approved task")
				approveTestEpic(t, f, epic)
				approval := readPlanApproval(t, f, epic).ID
				b1 := createNestedPlanBlocker(t, f, epic, "b1")
				linkPlanBlocker(t, f, b1, target)
				b2 := createNestedPlanBlocker(t, f, epic, "b2")
				linkPlanBlocker(t, f, b2, b1)
				assertNestedPlanNext(t, f, epic, approval, b2)

				blocker := b1
				if name == "b2" {
					blocker = b2
				}
				tc.edit(t, f, blocker, other)
				change := blocker + " " + tc.field + " changed"
				assertNestedPlanStale(t, f, epic, approval, change)
				if tc.name == "second link" && name == "b2" {
					if got := f.run("rebuild"); got.err != nil {
						t.Fatalf("rebuild = %#v", got)
					}
					assertNestedPlanStale(t, f, epic, approval, change)
					assertNestedPlanStale(t, importNestedPlan(t, f), epic, approval, change)
				}
			})
		}
	}
}

func TestEpicPlanNestedBlockerDoesNotRenewTarget(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	target := epicDoneChild(t, f, epic, "planned")
	approveTestEpic(t, f, epic)
	approval := readPlanApproval(t, f, epic).ID
	b1 := createNestedPlanBlocker(t, f, epic, "b1")
	linkPlanBlocker(t, f, b1, target)
	assertNestedPlanNext(t, f, epic, approval, b1)

	// Qualifying another blocker must not refresh the earlier blocker's plan.
	addPlanCriterion(t, f, b1, "Changed before discovering b2", 2)
	change := b1 + " criteria changed"
	assertNestedPlanStale(t, f, epic, approval, change)
	b2 := createNestedPlanBlocker(t, f, epic, "b2")
	linkPlanBlocker(t, f, b2, b1)
	assertNestedPlanStale(t, f, epic, approval, change)
}

func assertNestedPlanStale(t *testing.T, f *statusFixture, epic, approval, change string) {
	t.Helper()
	shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	a := shown["epic_approval"].(map[string]any)
	changes, _ := a["changes"].([]any)
	if a["state"] != "stale" || a["decision_id"] != approval || !slices.Contains(changes, any(change)) {
		t.Fatalf("approval = %v, want stale under %s with %q", a, approval, change)
	}
	next, _ := lifecycleResult(t, f.run("--json", "next", "--epic", epic), "next.get")
	if next["kind"] != "none" {
		t.Fatalf("stale plan served work: %v", next)
	}
}

func importNestedPlan(t *testing.T, f *statusFixture) *statusFixture {
	t.Helper()
	archive := filepath.Join(t.TempDir(), "nested-blockers.zip")
	lifecycleResult(t, f.run("--json", "export", "create", archive), "export.create")
	root := gittest.NewWorkspace(t)
	imported := &statusFixture{t: t, workspace: root, clock: time.Now, configHome: t.TempDir(), home: t.TempDir()}
	lifecycleResult(t, imported.run("--json", "export", "import", archive, "--repository", root, "--idempotency-key", "nested-import"), "export.import")
	return imported
}

func createNestedPlanBlocker(t *testing.T, f *statusFixture, epic, name string) string {
	t.Helper()
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", name, "--lane", "standard", "--epic", epic, "--priority", "3", "--actor", "agent:builder", "--idempotency-key", name), "issue.create")
	blocker := created["issue"].(map[string]any)["id"].(string)
	addPlanCriterion(t, f, blocker, "Solve "+name, 1)
	return blocker
}

func assertNestedPlanNext(t *testing.T, f *statusFixture, epic, approval, task string) {
	t.Helper()
	shown, _ := lifecycleResult(t, f.run("--json", "show", epic), "issue.show")
	a := shown["epic_approval"].(map[string]any)
	if a["state"] != "current" || a["decision_id"] != approval || a["changes"] != nil {
		t.Fatalf("approval for %s = %v, want current under %s", task, a, approval)
	}
	next, _ := lifecycleResult(t, f.run("--json", "next", "--epic", epic), "next.get")
	if next["kind"] != "new" || next["task"].(map[string]any)["id"] != task {
		t.Fatalf("next = %v, want new task %s", next, task)
	}
}
