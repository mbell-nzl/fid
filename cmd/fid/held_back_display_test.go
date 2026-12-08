package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestStatusReadyOmitsTasksInBlockedEpics(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, relation, blockerState string
		held, blocked                bool
	}{
		{"forward link", "blocks", "todo", false, true},
		{"inverse link and held task", "blocked_by", "in_progress", true, true},
		{"completed blocker", "blocks", "done", false, false},
		{"cancelled blocker", "blocked_by", "cancelled", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fixture := newStatusFixture(t, time.Hour)
			rows := []readyCommandRow{
				statusEpic("FID-eeeeee", "Held back epic", "in_progress", intPointer(1)),
				statusTask("FID-aaaaaa", "Started work stays visible", "in_progress", stringPointer("FID-eeeeee"), nil, nil),
				statusEpic("FID-ffffff", "Held back unstarted epic", "todo", intPointer(2)),
				statusTask("FID-123456", "Held back unstarted work", "todo", stringPointer("FID-ffffff"), nil, nil),
				statusTask("FID-bbbbbb", "Epic blocker", test.blockerState, nil, nil, intPointer(1)),
				statusTask("FID-cccccc", "Available work", "todo", nil, nil, intPointer(2)),
				statusTask("FID-dddddd", "Directly blocked work", "todo", nil, nil, intPointer(3)),
			}
			for index := range 11 {
				rows = append(rows, statusTask(fmt.Sprintf("FID-0000%02d", index), "Held back work", "todo", stringPointer("FID-eeeeee"), nil, nil))
			}
			link := [3]string{"FID-bbbbbb", "blocks", "FID-eeeeee"}
			unstartedLink := [3]string{"FID-bbbbbb", "blocks", "FID-ffffff"}
			if test.relation == "blocked_by" {
				link = [3]string{"FID-eeeeee", "blocked_by", "FID-bbbbbb"}
				unstartedLink = [3]string{"FID-ffffff", "blocked_by", "FID-bbbbbb"}
			}
			fixture.seed(rows, [][3]string{link, unstartedLink, {"FID-cccccc", "blocks", "FID-dddddd"}})
			if test.held {
				fixture.hold("HLD-0a0a0a", "FID-000000", "/tmp/other-worktree", time.Minute)
			}
			status := commandResultFields(t, fixture, "status")
			ready := status["ready"].(map[string]any)
			if all := commandResultFields(t, fixture, "status", "--all"); !reflect.DeepEqual(ready, all["ready"]) {
				t.Fatalf("--all changed JSON READY: %v -> %v", ready, all["ready"])
			}
			next := commandResultFields(t, fixture, "next")
			assertReadyMatchesQueue(t, ready, next)
			if ready["next"] != next["task"].(map[string]any)["id"] {
				t.Fatalf("READY next = %v, next selected %v", ready["next"], next["task"])
			}
			if got := len(ready["epics"].([]any)); (got == 0) != test.blocked {
				t.Fatalf("READY epics = %v, blocked = %v", ready["epics"], test.blocked)
			}
			started := status["in_progress"].(map[string]any)["epics"].([]any)[0].(map[string]any)
			if started["tasks"].([]any)[0].(map[string]any)["id"] != "FID-aaaaaa" {
				t.Fatalf("started work disappeared: %v", started)
			}
			queued := 0
			for _, item := range next["queue"].([]any) {
				if epic := item.(map[string]any)["epic_id"]; epic == "FID-eeeeee" || epic == "FID-ffffff" {
					queued++
				}
			}
			if queued != 12 {
				t.Fatalf("next has %d held-back tasks, want 12: %v", queued, next["queue"])
			}
			for _, args := range [][]string{{"status"}, {"status", "--all"}} {
				text := fixture.run(args...)
				if text.err != nil {
					t.Fatal(text.err)
				}
				_, readyText, _ := strings.Cut(text.stdout, "  READY\n")
				if strings.Contains(readyText, "Held back") == test.blocked {
					t.Fatalf("READY with blocked=%v:\n%s", test.blocked, text.stdout)
				}
				if test.blocked && (!strings.Contains(readyText, "Available work") || !strings.Contains(readyText, "Directly blocked work") || strings.Contains(readyText, "more: fid status --all")) {
					t.Fatalf("held-back work affected visible rows or cap:\n%s", text.stdout)
				}
			}
		})
	}
}

func TestNextExplainShowsReadyTasksBeforeSkippedTasks(t *testing.T) {
	t.Parallel()
	for _, claim := range []bool{false, true} {
		t.Run(fmt.Sprintf("claim=%v", claim), func(t *testing.T) {
			t.Parallel()
			fixture := newStatusFixture(t, time.Hour)
			nextWork(fixture)
			// Blocked work that would unblock another task leads the planner's
			// queue, but must follow eligible work in the explanation.
			fixture.seed(nil, [][3]string{{"FID-c2d4e5", "blocks", "FID-2f2e3d"}})
			args := []string{"next", "--explain"}
			if claim {
				args = append(args, "--claim", "--actor", "agent:codex", "--model", "codex/gpt-6.1-sol")
			}
			selected := commandResultFields(t, fixture, args...)
			if selected["task"].(map[string]any)["id"] != "FID-9f13aa" {
				t.Fatalf("explain selected different work: %v", selected["task"])
			}
			queueBefore := selected["queue"].([]any)
			// A claim moves the task to the resume position on the next read.
			// Compare repeated reads in that same state below.
			if claim {
				queueBefore = commandResultFields(t, fixture, "next")["queue"].([]any)
			}
			text := fixture.run(args...)
			if text.err != nil {
				t.Fatal(text.err)
			}
			_, order, _ := strings.Cut(text.stdout, "  IN ORDER\n")
			want := []string{"FID-9f13aa", "FID-0d4e8b", "FID-77aa01", "FID-c2d4e5", "FID-1f2e3d", "FID-2f2e3d", "FID-3f2e3d"}
			last := -1
			for _, id := range want {
				index := strings.Index(order, id)
				if index <= last {
					t.Fatalf("explain order differs from %v:\n%s", want, text.stdout)
				}
				last = index
			}
			queueAfter := commandResultFields(t, fixture, "next")["queue"].([]any)
			if !reflect.DeepEqual(queueBefore, queueAfter) {
				t.Fatalf("explain changed JSON queue: %v -> %v", queueBefore, queueAfter)
			}
			if claim && queueAfter[0].(map[string]any)["id"] != "FID-9f13aa" {
				t.Fatalf("claim didn't resume selected work: %v", queueAfter)
			}
		})
	}
}
