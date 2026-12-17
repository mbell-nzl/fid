package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
)

func TestTerminalWidthWrapsLongWorktreeVerdicts(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"status"}, {"next", "--explain"}} {
		for _, directory := range []string{
			"worktree-with-a-moderately-long-directory-name",
			"worktree with a moderately long directory name",
		} {
			t.Run(args[0]+"/"+directory, func(t *testing.T) {
				t.Parallel()
				f := terminalWidthFixture(t)
				f.seed([]readyCommandRow{statusTask("FID-77aa01", "Another ready task", "todo", nil, nil, nil)}, nil)
				f.hold("HLD-0a0a0a", "FID-9f13aa", filepath.Join(t.TempDir(), directory), 20*time.Minute)
				for _, width := range []int{terminalFloor, 72, 140} {
					f.screen = &display.Screen{Width: width, Height: 200}
					out := f.run(args...)
					if out.err != nil || out.stderr != "" {
						t.Fatalf("%v at width %d = %#v", args, width, out)
					}
					assertTerminalBox(t, out.stdout, width, filepath.Join(f.configHome, "fid", "config.toml"))
					if width == terminalFloor {
						want := strings.Repeat(" ", width-2-len("working in")) + "working in\n" +
							strings.Repeat(" ", width-2-len(directory)) + directory + "\n"
						if !strings.Contains(out.stdout, want) {
							t.Fatalf("%v lost the whole directory or flush-right verdict lines; want %q in:\n%s", args, want, out.stdout)
						}
					} else if !strings.Contains(out.stdout, "working in "+directory+"\n") {
						t.Fatalf("%v wrapped a verdict that fits width %d:\n%s", args, width, out.stdout)
					}
				}
			})
		}
	}
}
