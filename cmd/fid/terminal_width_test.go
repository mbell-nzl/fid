package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
)

const terminalFloor = 53

// The longest generated issue ID uses a 16-character prefix and six hex
// characters. A labelled reference at the floor still has ten title columns.
const terminalEpic = "A123456789012345-abcdef"
const terminalSpec = "docs/briefs/CLI polish with preserved spaces.md"

func terminalWidthFixture(t *testing.T) *statusFixture {
	t.Helper()
	f := cloneStatusFixture(t, 100*time.Hour)
	f.seed([]readyCommandRow{
		statusEpic(terminalEpic, "Read longer issue descriptions while keeping every section easy to scan", "in_progress", nil),
		statusTask("FID-71a0c2", "Draw status, show and next at the terminal's width with the existing formatting", "in_progress", stringPointer(terminalEpic), nil, intPointer(1)),
		statusTask("FID-9f13aa", "Use all the available room for this task's description before cutting it with an ellipsis", "todo", stringPointer(terminalEpic), nil, intPointer(2)),
		showSubtask("FID-aa01b2", "Keep the existing colours, spacing and symbols when more room is available", "todo", stringPointer("FID-71a0c2")),
	}, nil)
	f.detail(showDetail{"FID-71a0c2", []string{"display", "terminal", "wrapping"}, terminalSpec, []string{
		"A criterion wraps at words and keeps its indentation while using every available column inside the box",
		"A terminal narrower than the floor still leaves ten columns for a title beside the longest generated ID",
	}})
	f.environ = []string{"PAGER=cat"}
	return f
}

func assertTerminalBox(t *testing.T, output string, width int, paths ...string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	for _, index := range []int{0, len(lines) - 1} {
		if got := display.VisibleWidth(lines[index]); got != width {
			t.Fatalf("border is %d columns, want %d: %q", got, width, lines[index])
		}
	}
	for _, line := range lines[1 : len(lines)-1] {
		if strings.HasSuffix(line, " ") {
			t.Fatalf("row ends in a space: %q", line)
		}
		if display.VisibleWidth(line) <= width-2 {
			continue
		}
		// A known path too wide for its value column must remain whole,
		// including spaces. These fixtures have no other oversized words.
		allowed := false
		for _, path := range paths {
			before, after, found := strings.Cut(line, path)
			if found && strings.Trim(after, ",.;") == "" && display.VisibleWidth(before)+display.VisibleWidth(path) > width-2 {
				allowed = true
			}
		}
		if !allowed {
			t.Fatalf("row exceeds column %d: %q", width-2, line)
		}
	}
}

func TestTerminalWidthGolden(t *testing.T) {
	t.Parallel()
	for _, command := range []struct {
		name string
		args []string
	}{
		{"status", []string{"status"}},
		{"show", []string{"show", "FID-71a0c2"}},
		{"next", []string{"next", "--explain"}},
	} {
		for _, size := range []struct {
			name  string
			width int
		}{{"wide", 140}, {"floor", terminalFloor}} {
			t.Run(command.name+"/"+size.name, func(t *testing.T) {
				t.Parallel()
				f := terminalWidthFixture(t)
				f.screen = &display.Screen{Width: size.width, Height: 200}
				result := f.run(command.args...)
				if result.err != nil || result.stderr != "" {
					t.Fatalf("%v = %#v", command.args, result)
				}
				assertTerminalBox(t, result.stdout, size.width, terminalSpec, filepath.Join(f.configHome, "fid", "config.toml"))
				if command.name == "show" && size.width == terminalFloor && !strings.Contains(result.stdout, "  Epic        ◆ "+terminalEpic+"  Read\n"+strings.Repeat(" ", 41)+"longer\n") {
					t.Fatalf("labelled reference lost its ten title columns:\n%s", result.stdout)
				}
				assertGolden(t, filepath.Join(command.name, "terminal-"+size.name+".txt"), f.placeholders(result.stdout))
			})
		}
	}
}

func TestTerminalWidthFallbackAndNoCap(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"status"}, {"show", "FID-71a0c2"}, {"next", "--explain"}} {
		t.Run(args[0], func(t *testing.T) {
			t.Parallel()
			f := terminalWidthFixture(t)
			piped := f.run(args...)
			jsonArgs := append([]string{"--json"}, args...)
			json := f.run(jsonArgs...)
			for _, test := range []struct {
				screen *display.Screen
				width  int
			}{
				{nil, 72},
				{&display.Screen{Width: 0, Height: 200}, 72},
				{&display.Screen{Width: -1, Height: 200}, 72},
				{&display.Screen{Width: 20, Height: 200}, terminalFloor},
				{&display.Screen{Width: terminalFloor - 1, Height: 200}, terminalFloor},
				{&display.Screen{Width: 240, Height: 200}, 240},
			} {
				f.screen = test.screen
				out := f.run(args...)
				if out.err != nil || out.stderr != "" {
					t.Fatalf("%v = %#v", args, out)
				}
				assertTerminalBox(t, out.stdout, test.width, terminalSpec, filepath.Join(f.configHome, "fid", "config.toml"))
				if test.width == 72 && out.stdout != piped.stdout {
					t.Fatal("unknown screen changed piped output")
				}
				if got := f.run(jsonArgs...); got.err != nil || got.stdout != json.stdout || got.stderr != json.stderr || json.err != nil {
					t.Fatalf("screen changed JSON: %#v, want %#v", got, json)
				}
			}
		})
	}
}

func TestTerminalWidthWrapsFidCommands(t *testing.T) {
	t.Parallel()
	f := cloneStatusFixture(t, 2*time.Hour)
	f.environ = []string{"PAGER=cat"}
	f.screen = &display.Screen{Width: terminalFloor, Height: 200}
	out := f.run("status")
	if out.err != nil || !strings.Contains(out.stdout, " \\\n          --") {
		t.Fatalf("narrow status lost its shell continuation: %#v", out)
	}
	assertTerminalBox(t, out.stdout, terminalFloor, filepath.Join(f.configHome, "fid", "config.toml"))
}

func TestTerminalWidthWrapsNextWorkingTimesAcrossMidnight(t *testing.T) {
	t.Parallel()
	f := terminalWidthFixture(t)
	f.hold("HLD-0a0a0a", "FID-71a0c2", "", -90*time.Minute)
	f.clock = func() time.Time { return statusNow.Add(130 * time.Minute) }
	f.screen = &display.Screen{Width: terminalFloor, Height: 200}
	out := f.run("next")
	if out.err != nil || !strings.Contains(strings.Join(strings.Fields(out.stdout), " "), "here, since 2026-11-08 23:30, until 00:30") {
		t.Fatalf("next lost the working times: %#v", out)
	}
	assertTerminalBox(t, out.stdout, terminalFloor)
}

func TestTerminalWidthPagerCountsPhysicalRows(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"status"}, {"show", "FID-71a0c2"}} {
		t.Run(args[0], func(t *testing.T) {
			t.Parallel()
			f := terminalWidthFixture(t)
			piped := f.run(args...)
			f.screen = &display.Screen{Width: 140, Height: 200}
			wide := f.run(args...)
			if piped.err != nil || wide.err != nil || strings.Count(wide.stdout, "\n") >= strings.Count(piped.stdout, "\n") {
				t.Fatalf("wide render did not use the extra room: piped %#v, wide %#v", piped, wide)
			}
			f.screen.Height = terminalRows(wide.stdout, f.screen.Width)
			record := filepath.Join(t.TempDir(), "paged")
			f.environ = []string{"PAGER=cat > " + record}
			fits := f.run(args...)
			if _, err := os.Stat(record); fits.err != nil || fits.stdout != wide.stdout || !os.IsNotExist(err) {
				t.Fatalf("wide output that fits was paged: %#v, record %v", fits, err)
			}
			// The floor is wider than this terminal. Fit even the paths
			// that wrap at the floor, then require paging only because the
			// actual terminal wraps the output into more physical rows.
			f.screen = &display.Screen{Width: 20, Height: 200}
			f.environ = []string{"PAGER=cat"}
			narrow := f.run(args...)
			if narrow.err != nil || narrow.stderr != "" {
				t.Fatalf("%v on a narrow terminal = %#v", args, narrow)
			}
			f.screen.Height = terminalRows(narrow.stdout, terminalFloor)
			if actual := terminalRows(narrow.stdout, f.screen.Width); actual <= f.screen.Height {
				t.Fatalf("fixture needs %d rows at terminal width %d, want more than %d at box width %d", actual, f.screen.Width, f.screen.Height, terminalFloor)
			}
			f.environ = []string{"PAGER=cat > " + record}
			paged := f.run(args...)
			contents, err := os.ReadFile(record)
			if narrow.err != nil || paged.err != nil || paged.stdout != "" || err != nil || string(contents) != narrow.stdout {
				t.Fatalf("%v on a narrow terminal did not page wrapped rows: %#v, record %q (%v)", args, paged, contents, err)
			}
		})
	}
}

func terminalRows(output string, width int) int {
	rows := 0
	for _, line := range strings.Split(strings.TrimSuffix(output, "\n"), "\n") {
		rows += max(1, (display.VisibleWidth(line)+width-1)/width)
	}
	return rows
}
