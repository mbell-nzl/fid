package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
)

func TestTerminalWidthWrapsNothingReadyWorktreeCounts(t *testing.T) {
	t.Parallel()
	for _, directory := range []struct {
		name string
		path string
	}{
		{"short", "fid-wt2"},
		{"long", "worktree-with-a-moderately-long-directory-name"},
		{"spaces", "worktree with a moderately long directory name"},
		{"overlong", strings.Repeat("long ", 30) + "worktree"},
	} {
		for _, args := range [][]string{{"next"}, {"next", "--explain"}} {
			t.Run(directory.name+"/"+strings.Join(args, " "), func(t *testing.T) {
				t.Parallel()
				f := cloneStatusFixture(t, 100*time.Hour)
				f.seed([]readyCommandRow{statusTask("FID-9f13aa", "A task being worked elsewhere", "in_progress", nil, nil, nil)}, nil)
				f.hold("HLD-0a0a0a", "FID-9f13aa", filepath.Join(t.TempDir(), directory.path), 20*time.Minute)
				for _, width := range []int{terminalFloor, 72, 140} {
					t.Run(fmt.Sprint(width), func(t *testing.T) {
						f.screen = &display.Screen{Width: width, Height: 200}
						out := f.run(args...)
						if out.err != nil || out.stderr != "" {
							t.Fatalf("%v at width %d = %#v", args, width, out)
						}
						paths := []string{}
						if display.VisibleWidth(directory.path) > width-2-len("    ") {
							paths = append(paths, directory.path)
						}
						assertTerminalBox(t, out.stdout, width, paths...)
						lines := strings.Split(strings.TrimSuffix(out.stdout, "\n"), "\n")
						for _, line := range lines[1 : len(lines)-1] {
							if display.VisibleWidth(line) > width-2 && strings.TrimSpace(line) != directory.path {
								t.Fatalf("overlong row must contain only the directory: %q", line)
							}
						}
						count := "1 being worked in " + directory.path
						if display.VisibleWidth(count) <= width-2-len("    ") {
							if !strings.Contains(out.stdout, count+"\n") {
								t.Fatalf("split a count that fits the row:\n%s", out.stdout)
							}
						} else {
							want := "  ○ Nothing ready here: 1 being worked in\n    " + directory.path + "\n"
							if !strings.Contains(out.stdout, want) {
								t.Fatalf("lost the summary's indent or whole directory; want %q in:\n%s", want, out.stdout)
							}
						}
						if len(args) == 1 && !strings.Contains(out.stdout, "      → fid next --explain\n") {
							t.Fatalf("lost the summary's next step:\n%s", out.stdout)
						}
					})
				}
			})
		}
	}
}
