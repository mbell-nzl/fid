package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
)

func TestIssueTitleWrappingGoldens(t *testing.T) {
	t.Parallel()
	f := cloneStatusFixture(t, time.Hour)
	const (
		epic     = "ABCDEFGHIJKLMNOP-e00001"
		ready    = "ABCDEFGHIJKLMNOP-a00001"
		blocked  = "ABCDEFGHIJKLMNOP-a00002"
		unicode  = "ABCDEFGHIJKLMNOP-a00003"
		longWord = "ABCDEFGHIJKLMNOP-a00004"
		short    = "ABCDEFGHIJKLMNOP-a00005"
	)
	f.environ = []string{"PAGER=cat"}
	f.setTarget()
	f.seed([]readyCommandRow{
		statusEpic(epic, "Read every issue title even when the terminal leaves little room", "todo", nil),
		statusTask(ready, "Keep the complete title readable across several terminal lines", "todo", stringPointer(epic), nil, intPointer(1)),
		statusTask(blocked, "Check abc\x1bdef controls before displaying the title", "todo", stringPointer(epic), nil, intPointer(2)),
		statusTask(unicode, "Read 你好世界🚀你好世界🚀你好世界 and emoji 🎉 to the end", "todo", stringPointer(epic), nil, intPointer(3)),
		statusTask(longWord, strings.Repeat("abcdefghij", 11), "todo", nil, nil, intPointer(4)),
		statusTask(short, "Short", "todo", nil, nil, intPointer(5)),
	}, [][3]string{{blocked, "blocked_by", ready}})
	seedPlanSQL(t, f, `UPDATE issues SET lane = 'standard' WHERE kind = 'task'`)
	for _, command := range []struct {
		name string
		args []string
	}{
		{"status", []string{"status"}},
		{"list", []string{"issue", "list"}},
		{"next", []string{"next"}},
		{"explain", []string{"next", "--explain"}},
		{"show-epic", []string{"show", epic}},
		{"show-task", []string{"show", blocked}},
	} {
		f.screen = nil
		jsonArgs := append([]string{"--json"}, command.args...)
		original := f.run(jsonArgs...)
		if original.err != nil || original.stderr != "" {
			t.Fatalf("%v = %#v", jsonArgs, original)
		}
		for _, width := range []int{53, 72, 120} {
			f.screen = &display.Screen{Width: width, Height: 200}
			got := f.run(command.args...)
			if got.err != nil || got.stderr != "" || strings.Contains(got.stdout, "…") {
				t.Fatalf("width %d, %v = %#v", width, command.args, got)
			}
			if command.name == "list" {
				for _, line := range strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n") {
					if display.VisibleWidth(line) > width || strings.HasSuffix(line, " ") {
						t.Fatalf("width %d: list line does not fit: %q", width, line)
					}
				}
			} else {
				assertTerminalBox(t, got.stdout, width)
			}
			assertGolden(t, fmt.Sprintf("titles/%s-%d.txt", command.name, width), got.stdout)
			if current := f.run(jsonArgs...); current != original {
				t.Fatalf("width %d changed %v JSON: %#v, want %#v", width, command.args, current, original)
			}
		}
	}
}

func TestEpicShowWrapsLongChildTitle(t *testing.T) {
	t.Parallel()
	f := cloneStatusFixture(t, time.Hour)
	const epic, task = "FID-e3a1c0", "FID-9f13aa"
	f.seed([]readyCommandRow{
		statusEpic(epic, "Epic with a long child title", "todo", nil),
		statusTask(task, strings.Repeat("abcdefghij", 8), "todo", stringPointer(epic), nil, nil),
	}, nil)
	seedPlanSQL(t, f, `UPDATE issues SET lane = 'standard' WHERE kind = 'task'`)
	f.screen = &display.Screen{Width: terminalFloor, Height: 200}
	got := f.run("show", epic)
	if got.err != nil || got.stderr != "" {
		t.Fatalf("show = %#v", got)
	}
	assertTerminalBox(t, got.stdout, terminalFloor)
	assertGolden(t, "titles/show-epic-long-word-53.txt", got.stdout)
}
