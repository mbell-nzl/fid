package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatusReadyEpicTaskCounts(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		statuses []string
		want     string
	}{
		{"empty", nil, "no tasks"},
		{"one cancelled", []string{"cancelled"}, "all tasks cancelled"},
		{"several cancelled", []string{"cancelled", "cancelled"}, "all tasks cancelled"},
		{"one remaining", []string{"cancelled", "todo"}, "1 task"},
		{"several remaining", []string{"cancelled", "todo", "todo"}, "2 tasks"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newStatusFixture(t, 0)
			rows := []readyCommandRow{statusEpic("FID-e00001", "Epic", "todo", nil)}
			for index, state := range test.statuses {
				rows = append(rows, statusTask(fmt.Sprintf("FID-a%05d", index), "Task", state, stringPointer("FID-e00001"), nil, nil))
			}
			f.seed(rows, nil)
			for _, args := range [][]string{{"status"}, {"status", "--all"}} {
				result := f.run(args...)
				if result.err != nil || result.stderr != "" {
					t.Fatalf("%v = %v:\n%s%s", args, result.err, result.stdout, result.stderr)
				}
				found := false
				for _, line := range strings.Split(result.stdout, "\n") {
					if strings.HasPrefix(line, "  ◆ FID-e00001 ") {
						found = true
						if !strings.HasSuffix(line, "  "+test.want) {
							t.Errorf("%v epic row = %q, want suffix %q", args, line, test.want)
						}
					}
				}
				if !found {
					t.Fatalf("%v has no READY epic row:\n%s", args, result.stdout)
				}
			}
		})
	}
}

func TestEpicNeedsYouGolden(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"txt", "json"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			f := newStatusFixture(t, 0)
			f.seed([]readyCommandRow{
				statusEpic("FID-e00001", "Finished epic", "todo", nil),
				statusTask("FID-a00001", "Cancelled task", "cancelled", stringPointer("FID-e00001"), nil, nil),
				statusEpic("FID-e00002", "Empty epic", "todo", nil),
				statusEpic("FID-e00003", "Open epic", "in_progress", nil),
				statusTask("FID-a00003", "Task in review", "in_review", stringPointer("FID-e00003"), nil, nil),
				statusEpic("FID-e00004", "Closed epic", "done", nil),
				statusTask("FID-a00004", "Finished task", "done", stringPointer("FID-e00004"), nil, nil),
				statusEpic("FID-e00005", "Cancelled epic", "cancelled", nil),
				statusTask("FID-a00005", "Cancelled task", "cancelled", stringPointer("FID-e00005"), nil, nil),
			}, nil)
			args := []string{"status"}
			if format == "json" {
				args = append(args, "--json")
			}
			f.golden(filepath.Join("epic-done", "status."+format), args...)
		})
	}
}
