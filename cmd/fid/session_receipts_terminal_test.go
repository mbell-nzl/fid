//go:build linux

package main

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
)

func TestSessionReceiptTerminal(t *testing.T) {
	t.Parallel()
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, test := range sessionReceiptCases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f, args := sessionReceiptFixture(t, test.name)
			for _, transport := range []struct {
				name    string
				screen  *display.Screen
				noColor string
				colour  bool
			}{
				{"pipe with stderr terminal", nil, "", false},
				{"terminal", &display.Screen{Width: 72, Height: 1}, "", true},
				{"NO_COLOR", &display.Screen{Width: 72, Height: 1}, "NO_COLOR=1", false},
				{"empty NO_COLOR", &display.Screen{Width: 72, Height: 1}, "NO_COLOR=", true},
			} {
				stdout, readOut := humanTestDestination(t, transport.screen)
				stderr, readErr := humanTestDestination(t, &display.Screen{Width: 53, Height: 1})
				cmd := newRootCommandAt(f.workspace)
				cmd.SetOut(stdout)
				cmd.SetErr(stderr)
				cmd.SetArgs(args)
				cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
					environ: []string{"PAGER=exit 99", "XDG_CONFIG_HOME=" + f.configHome, transport.noColor},
					now:     func() time.Time { return statusNow }, screen: display.TerminalScreen,
				}))
				err := cmd.Execute()
				out, diagnostics := readOut(), readErr()
				if err != nil || diagnostics != "" || ansi.ReplaceAllString(out, "") != test.want+"\n" {
					t.Fatalf("%s: stdout %q, stderr %q, error %v; want %q", transport.name, out, diagnostics, err, test.want+"\n")
				}
				if transport.colour {
					if !strings.HasPrefix(out, "\033[32m✓ ") || !strings.Contains(out, "\033[36mFID-9f13aa\033[0m") {
						t.Fatalf("%s missing success or ID role: %q", transport.name, out)
					}
				} else if strings.ContainsRune(out, '\x1b') {
					t.Fatalf("%s contains ANSI: %q", transport.name, out)
				}
			}
		})
	}
}

func TestSessionReceiptWrappedTerminal(t *testing.T) {
	t.Parallel()
	f, args := sessionReceiptFixture(t, "handoff-one")
	number := strings.Repeat("1234567890", 9)
	args[6] = "https://github.com/mbell-nzl/fid/pull/" + number
	f.screen = &display.Screen{Width: 53, Height: 1}
	plain := f.run(args...)
	if plain.err != nil || plain.stderr != "" || strings.Count(plain.stdout, "\n") < 2 {
		t.Fatalf("long receipt = %#v, want wrapped success", plain)
	}
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, noColor := range []string{"", "NO_COLOR=1"} {
		stdout, readOut := humanTestDestination(t, f.screen)
		stderr, readErr := humanTestDestination(t, &display.Screen{Width: 160, Height: 1})
		cmd := newRootCommandAt(f.workspace)
		cmd.SetOut(stdout)
		cmd.SetErr(stderr)
		cmd.SetArgs(args)
		cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
			environ: []string{"PAGER=exit 99", "XDG_CONFIG_HOME=" + f.configHome, noColor},
			now:     func() time.Time { return statusNow }, screen: display.TerminalScreen,
		}))
		err := cmd.Execute()
		out, diagnostics := readOut(), readErr()
		if err != nil || diagnostics != "" || ansi.ReplaceAllString(out, "") != plain.stdout || strings.ContainsRune(out, '\x1b') != (noColor == "") || !strings.Contains(out, "#"+number) {
			t.Fatalf("wrapped terminal: stdout %q, stderr %q, error %v; want %#v", out, diagnostics, err, plain)
		}
		if noColor == "" {
			for index, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
				if !strings.HasSuffix(line, "\033[0m") || index > 0 && !strings.HasPrefix(line, "  \033[32m") {
					t.Fatalf("wrapped line lost its colour boundary: %q", line)
				}
			}
		}
	}
}
