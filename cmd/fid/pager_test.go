package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
)

// newPagerFixture is showWork's project whose PAGER records what it reads
// in record, and its environment in record.env. The pager runs through sh,
// as $PAGER with arguments does, so no test runs a file just written.
func newPagerFixture(t *testing.T) (fixture *statusFixture, record string) {
	t.Helper()
	fixture = newStatusFixture(t, 100*time.Hour)
	fixture.setTarget()
	fixture.writeRecord(statusRecordLine{"pushed", 3 * time.Hour, ""})
	showWork(fixture)
	directory := t.TempDir()
	script, record := filepath.Join(directory, "pager.sh"), filepath.Join(directory, "paged")
	if err := os.WriteFile(script, []byte("env > \"$1.env\"\ncat > \"$1\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.environ = []string{"PATH=" + os.Getenv("PATH"), "PAGER=/bin/sh " + script + " " + record}
	return fixture, record
}

// On a terminal, status, show and issue list page text taller than the screen,
// as it would be printed; JSON, text that fits and piped output never page.
// Confirmation previews keep their prompt visible without a pager.
func TestStatusAndShowPageLongTextOnATerminal(t *testing.T) {
	t.Parallel()
	short, tall := &display.Screen{Width: 80, Height: 8}, &display.Screen{Width: 80, Height: 60}
	for _, test := range []struct {
		name   string
		args   []string
		screen *display.Screen
		paged  bool
	}{
		{"status taller than the screen", []string{"status"}, short, true},
		{"show taller than the screen", []string{"show", "FID-e3a1c0"}, short, true},
		{"show that fits", []string{"show", "FID-e3a1c0"}, tall, false},
		{"show piped", []string{"show", "FID-e3a1c0"}, nil, false},
		{"status JSON", []string{"--json", "status"}, short, false},
		{"show JSON", []string{"--json", "show", "FID-e3a1c0"}, short, false},
		{"next never pages", []string{"next", "--explain"}, short, false},
		{"issue list taller than the screen", []string{"issue", "list"}, short, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			fixture, record := newPagerFixture(t)
			fixture.screen = test.screen
			environ := fixture.environ
			fixture.environ = append(append([]string{}, environ...), "PAGER=cat")
			printed := fixture.run(test.args...)
			fixture.environ = environ
			result := fixture.run(test.args...)
			paged, err := os.ReadFile(record)
			if result.err != nil || result.stderr != "" || printed.err != nil || (err == nil) != test.paged {
				t.Fatalf("%v = %v, stderr %q; paged %v, want %v", test.args, result.err, result.stderr, err == nil, test.paged)
			}
			if !test.paged {
				if result.stdout != printed.stdout {
					t.Fatalf("%v printed %q, want %q", test.args, result.stdout, printed.stdout)
				}
				return
			}
			pagerEnviron, err := os.ReadFile(record + ".env")
			if err != nil || result.stdout != "" || string(paged) != printed.stdout || !slices.Contains(strings.Split(string(pagerEnviron), "\n"), "LESS=FRX") {
				t.Fatalf("%v printed %q and paged %q with environment %q (%v), want %q paged with LESS=FRX", test.args, result.stdout, paged, pagerEnviron, err, printed.stdout)
			}
		})
	}
	t.Run("confirmation preview never pages", func(t *testing.T) {
		t.Parallel()
		fixture, record := newPagerFixture(t)
		before := reviewProjection(t, fixture)
		cmd := newRootCommandAt(fixture.workspace)
		old, _, _ := cmd.Find([]string{"epic"})
		cmd.RemoveCommand(old)
		cmd.AddCommand(newEpicCommandWithTerminal(func(any) bool { return true }))
		cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
			environ: append(fixture.environ, "XDG_CONFIG_HOME="+fixture.configHome),
			now:     func() time.Time { return statusNow },
			screen:  func(io.Writer) *display.Screen { return short },
		}))
		var out, prompt bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&prompt)
		cmd.SetIn(strings.NewReader("no\n"))
		cmd.SetArgs([]string{"epic", "approve", "FID-e3a1c0", "--actor", "human:mark", "--reason", "Inspect the preview"})
		if err := cmd.Execute(); err != nil || out.Len() != 0 ||
			!strings.HasPrefix(prompt.String(), "╭ fid epic approve ") ||
			!strings.Contains(prompt.String(), "  PLAN\n") ||
			!strings.Contains(prompt.String(), "Type FID-e3a1c0 to approve: ") ||
			strings.Count(prompt.String(), "\n") <= short.Height {
			t.Fatalf("preview = %v, stdout %q, stderr %q; want long preview and prompt on stderr", err, out.String(), prompt.String())
		}
		if _, err := os.Stat(record); !os.IsNotExist(err) {
			t.Fatalf("confirmation preview invoked pager: %v", err)
		}
		if reviewProjection(t, fixture) != before {
			t.Fatal("declining the preview changed state")
		}
	})
}
