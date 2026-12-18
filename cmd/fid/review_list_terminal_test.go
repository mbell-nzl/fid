//go:build linux

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
)

func TestReviewListTerminalLayout(t *testing.T) {
	t.Parallel()
	f := reviewFixture(t)
	in := reviewInput()
	in["findings"] = []any{reviewFinding("minor")}
	lifecycleResult(t, recordReview(t, f, in, "layout", "human:courier"), "review.record")
	for _, test := range []struct {
		name    string
		screen  *display.Screen
		noColor string
		width   int
		colour  bool
	}{
		{"pipe", nil, "", 72, false},
		{"terminal", &display.Screen{Width: 100, Height: 80}, "", 100, true},
		{"floor", &display.Screen{Width: 20, Height: 80}, "", 53, true},
		{"no cap", &display.Screen{Width: 240, Height: 80}, "", 240, true},
		{"unknown size", &display.Screen{}, "", 72, true},
		{"NO_COLOR", &display.Screen{Width: 100, Height: 80}, "1", 100, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stdout, readOut := humanTestDestination(t, test.screen)
			cmd := newRootCommandAt(f.workspace)
			cmd.SetOut(stdout)
			var stderr bytes.Buffer
			cmd.SetErr(&stderr)
			cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
				environ: []string{"XDG_CONFIG_HOME=" + f.configHome, "NO_COLOR=" + test.noColor, "PAGER=cat"},
				now:     func() time.Time { return statusNow }, screen: display.TerminalScreen,
			}))
			cmd.SetArgs([]string{"review", "list", "FID-9f13aa"})
			if err := cmd.Execute(); err != nil || stderr.Len() != 0 {
				t.Fatalf("list: %v, stderr %q", err, stderr.String())
			}
			got := readOut()
			lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
			if display.VisibleWidth(lines[0]) != test.width || display.VisibleWidth(lines[len(lines)-1]) != test.width {
				t.Errorf("box width: %q; want %d", got, test.width)
			}
			for _, roleText := range []string{"\033[36mFID-9f13aa\033[0m", "\033[33mminor\033[0m", "\033[32mAPPROVE\033[0m"} {
				if strings.Contains(got, roleText) != test.colour {
					t.Errorf("role %q colour=%v: %q", roleText, test.colour, got)
				}
			}
			if !test.colour && strings.Contains(got, "\033") {
				t.Errorf("unexpected ANSI: %q", got)
			}
		})
	}
}

func TestReviewListPaging(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		screen *display.Screen
		json   bool
		paged  bool
	}{
		{"long terminal read", &display.Screen{Width: 100, Height: 2}, false, true},
		{"fits", &display.Screen{Width: 100, Height: 80}, false, false},
		{"pipe", nil, false, false},
		{"JSON", &display.Screen{Width: 100, Height: 2}, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := reviewFixture(t)
			record := filepath.Join(t.TempDir(), "paged")
			f.screen = test.screen
			f.environ = []string{"PAGER=cat"}
			args := []string{"review", "list", "FID-9f13aa"}
			if test.json {
				args = append([]string{"--json"}, args...)
			}
			printed := f.run(args...)
			f.environ = []string{"PAGER=cat > \"$PAGER_RECORD\"", "PAGER_RECORD=" + record, "PATH=" + os.Getenv("PATH")}
			got := f.run(args...)
			paged, err := os.ReadFile(record)
			if got.err != nil || printed.err != nil || got.stderr != "" || printed.stderr != "" || (err == nil) != test.paged {
				t.Fatalf("list: %#v, paged=%v, want %v", got, err == nil, test.paged)
			}
			if test.paged {
				if got.stdout != "" || string(paged) != printed.stdout {
					t.Fatalf("paged %q, stdout %q; want %q", paged, got.stdout, printed.stdout)
				}
			} else if got.stdout != printed.stdout {
				t.Fatalf("direct output changed: %q; want %q", got.stdout, printed.stdout)
			}
		})
	}
}
