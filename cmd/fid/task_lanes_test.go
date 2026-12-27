package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
)

func TestTaskLaneBoard(t *testing.T) {
	t.Parallel()
	f := cloneStatusFixture(t, time.Hour)
	f.setTarget()
	const assured = "A123456789012345-000001"
	const routine = "A123456789012345-000002"
	const standard = "A123456789012345-000003"
	const unset = "A123456789012345-000004"
	f.seed([]readyCommandRow{
		statusTask(assured, "Change the configuration that controls how the project applies its required checks", "todo", nil, nil, intPointer(1)),
		statusTask(routine, "Fix spelling in the contributor guide", "todo", nil, nil, intPointer(2)),
		statusTask(standard, "Build the remaining export feature", "in_progress", nil, nil, nil),
		statusTask(unset, "Decide which work comes after the export", "todo", nil, nil, nil),
	}, nil)
	seedPlanSQL(t, f, `UPDATE issues SET lane=CASE id WHEN '`+assured+`' THEN 'assured' WHEN '`+routine+`' THEN 'routine' WHEN '`+standard+`' THEN 'standard' END`)
	f.hold("HLD-0a0a0a", standard, "/missing-worktree", 2*time.Hour)

	board := commandResultFields(t, f, "status")
	selection := commandResultFields(t, f, "next")
	assertTaskLane(t, selection["task"].(map[string]any), "assured")
	want := map[string]any{assured: "assured", routine: "routine", standard: "standard", unset: nil}
	for _, list := range [][]any{
		board["in_progress"].(map[string]any)["tasks"].([]any),
		board["ready"].(map[string]any)["tasks"].([]any),
		selection["queue"].([]any),
	} {
		for _, raw := range list {
			task := raw.(map[string]any)
			assertTaskLane(t, task, want[task["id"].(string)])
		}
	}
	needsYou := board["needs_you"].([]any)[0].(map[string]any)
	assertTaskLane(t, needsYou, "standard")
	for _, width := range []int{terminalFloor, 72, 110} {
		f.screen = &display.Screen{Width: width, Height: 200}
		for _, args := range [][]string{{"status"}, {"next", "--explain"}} {
			got := f.run(args...)
			if got.err != nil || got.stderr != "" {
				t.Fatalf("%v = %#v", args, got)
			}
			assertTerminalBox(t, got.stdout, width)
			for _, id := range []string{assured, routine, standard, unset} {
				if !strings.Contains(got.stdout, id) {
					t.Fatalf("%v lost the full ID %s:\n%s", args, id, got.stdout)
				}
			}
			assertGolden(t, fmt.Sprintf("task-lanes/%s-%d.txt", args[0], width), f.placeholders(got.stdout))
		}
	}
	claimed, _ := decodeNext(t, f.run("--json", "next", "--claim", "--actor", "human:mark"), "next.claim")
	assertTaskLane(t, claimed["task"].(map[string]any), "assured")
}

func assertTaskLane(t *testing.T, task map[string]any, want any) {
	t.Helper()
	if lane, ok := task["lane"]; !ok || lane != want {
		t.Fatalf("expected lane %v in %+v", want, task)
	}
}

func TestEpicTaskLanesGolden(t *testing.T) {
	t.Parallel()
	f := cloneStatusFixture(t, time.Hour)
	const epic = "FID-e3a1c0"
	const assured = "A123456789012345-000001"
	const standard = "A123456789012345-000002"
	const routine = "A123456789012345-000003"
	const unset = "A123456789012345-000004"
	const cancelled = "A123456789012345-000005"
	f.seed([]readyCommandRow{
		statusEpic(epic, "An epic with task lanes", "in_progress", nil),
		statusTask(assured, "Change the configuration that controls the project's checks", "in_progress", stringPointer(epic), intPointer(1), nil),
		statusTask(standard, "Build the remaining export feature", "todo", stringPointer(epic), intPointer(2), nil),
		statusTask(routine, "Fix spelling in the contributor guide", "done", stringPointer(epic), intPointer(3), nil),
		statusTask(unset, "Decide which work comes after the export", "todo", stringPointer(epic), intPointer(4), nil),
		statusTask(cancelled, "Remove the old export screen", "cancelled", stringPointer(epic), intPointer(5), nil),
	}, [][3]string{{standard, "blocked_by", assured}})
	seedPlanSQL(t, f, `UPDATE issues SET lane=CASE id WHEN '`+assured+`' THEN 'assured' WHEN '`+standard+`' THEN 'standard' WHEN '`+routine+`' THEN 'routine' WHEN '`+cancelled+`' THEN 'assured' END WHERE kind='task'`)

	want := map[string]any{assured: "assured", standard: "standard", routine: "routine", unset: nil, cancelled: "assured"}
	children := commandResultFields(t, f, "show", epic)["children"].([]any)
	if len(children) != len(want) {
		t.Fatalf("children = %v", children)
	}
	for _, raw := range children {
		child := raw.(map[string]any)
		id := child["id"].(string)
		lane, ok := want[id]
		if !ok {
			t.Fatalf("unexpected child %s", id)
		}
		assertTaskLane(t, child, lane)
	}
	f.golden("task-lanes/epic.json", "--json", "show", epic)
	for _, width := range []int{72, 110} {
		f.screen = &display.Screen{Width: width, Height: 200}
		got := f.run("show", epic)
		if got.err != nil || got.stderr != "" {
			t.Fatalf("show = %#v", got)
		}
		assertTerminalBox(t, got.stdout, width)
		assertGolden(t, fmt.Sprintf("task-lanes/epic-%d.txt", width), got.stdout)
	}
}

func assertActiveTaskLane(t *testing.T, f *statusFixture, want string) {
	t.Helper()
	const id = "FID-9f13aa"
	status := commandResultFields(t, f, "status")["in_progress"].(map[string]any)
	tasks := status["epics"].([]any)[0].(map[string]any)["tasks"].([]any)
	next := commandResultFields(t, f, "next")["queue"].([]any)
	for _, list := range [][]any{tasks, next} {
		found := false
		for _, raw := range list {
			if task := raw.(map[string]any); task["id"] == id {
				assertTaskLane(t, task, want)
				found = true
			}
		}
		if !found {
			t.Fatalf("%s missing from %v", id, list)
		}
	}
	assertEpicChildLane(t, f, "FID-e3a1c0", id, want)
}

func assertEpicChildLane(t *testing.T, f *statusFixture, epic, task, want string) {
	t.Helper()
	before := startEventCount(t, f.workspace)
	fields := commandResultFields(t, f, "show", epic)
	found := false
	for _, raw := range fields["children"].([]any) {
		child := raw.(map[string]any)
		if child["id"] == task {
			assertTaskLane(t, child, want)
			found = true
		}
	}
	if !found {
		t.Fatalf("missing task %s in children %v", task, fields["children"])
	}
	label := want
	if want == "assured" {
		label = "ASSURED"
	}
	out := f.run("show", epic)
	if out.err != nil || !strings.Contains(strings.Join(strings.Fields(out.stdout), " "), task+" ["+label+"]") {
		t.Fatalf("show missing task %s with lane %s: %#v", task, want, out)
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("show wrote an Event")
	}
}
