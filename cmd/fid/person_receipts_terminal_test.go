//go:build linux

package main

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
)

func runPersonReceiptTerminal(t *testing.T, f *statusFixture, args []string, screen *display.Screen, noColor string) commandExecutionResult {
	t.Helper()
	stdout, readOut := humanTestDestination(t, screen)
	stderr, readErr := humanTestDestination(t, &display.Screen{Width: 160, Height: 1})
	cmd := newRootCommandAt(f.workspace)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetArgs(args)
	now := f.clock
	if now == nil {
		now = func() time.Time { return statusNow }
	}
	cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
		environ: []string{"PAGER=exit 99", "XDG_CONFIG_HOME=" + f.configHome, noColor},
		now:     now, screen: display.TerminalScreen,
	}))
	err := cmd.Execute()
	return commandExecutionResult{stdout: readOut(), stderr: readErr(), err: err}
}

func TestPersonReceiptTerminal(t *testing.T) {
	t.Parallel()
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, name := range []string{"accept", "answer", "hold", "rework"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, args, want := personReceiptFixture(t, name, true)
			for _, transport := range []struct {
				name    string
				screen  *display.Screen
				noColor string
				colour  bool
			}{
				{"pipe with stderr terminal", nil, "", false},
				{"terminal", &display.Screen{Width: 53, Height: 1}, "", true},
				{"NO_COLOR", &display.Screen{Width: 53, Height: 1}, "NO_COLOR=1", false},
				{"empty NO_COLOR", &display.Screen{Width: 53, Height: 1}, "NO_COLOR=", true},
			} {
				f.screen = transport.screen
				plain := f.run(args...)
				got := runPersonReceiptTerminal(t, f, args, transport.screen, transport.noColor)
				out := got.stdout
				if got.err != nil || got.stderr != "" || ansi.ReplaceAllString(out, "") != plain.stdout ||
					personDecisionID.ReplaceAllString(strings.Join(strings.Fields(plain.stdout), " "), "PDN-<new>") != want {
					t.Fatalf("%s: %#v; want %#v (%q)", transport.name, got, plain, want)
				}
				if !transport.colour {
					if strings.ContainsRune(out, '\x1b') {
						t.Fatalf("%s contains ANSI: %q", transport.name, out)
					}
					continue
				}
				id := "FID-9f13aa"
				if name == "hold" {
					id = args[1]
				}
				if !strings.HasPrefix(out, "\033[32m✓ ") || !strings.Contains(out, "\033[36m"+id+"\033[0m") {
					t.Fatalf("%s missing success or ID role: %q", transport.name, out)
				}
				if name == "accept" && !strings.Contains(out, "\033[36m"+personDecisionID.FindString(out)+"\033[0m") {
					t.Fatalf("acceptance decision lacks ID role: %q", out)
				}
				for index, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
					if !strings.HasSuffix(line, "\033[0m") || index > 0 && !strings.HasPrefix(line, "  \033[") {
						t.Fatalf("wrapped line lost its colour boundary: %q", line)
					}
				}
			}
		})
	}
}

func TestPersonReceiptRefusalTerminal(t *testing.T) {
	t.Parallel()
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, name := range []string{"accept", "answer", "hold", "rework"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, args, _ := personReceiptFixture(t, name, false)
			for i, arg := range args {
				if arg == "human:mark" {
					args[i] = "agent:builder"
				}
			}
			// Match stderr's width for the plain reference; stdout is a pipe.
			f.screen = &display.Screen{Width: 160, Height: 1}
			plain := f.run(args...)
			for _, noColor := range []string{"", "NO_COLOR=1", "NO_COLOR="} {
				got := runPersonReceiptTerminal(t, f, args, nil, noColor)
				if cli.ExitCode(got.err) != 5 || got.stdout != "" || ansi.ReplaceAllString(got.stderr, "") != plain.stderr ||
					strings.ContainsRune(got.stderr, '\x1b') != (noColor != "NO_COLOR=1") {
					t.Fatalf("%s: %#v, want stderr-only refusal %#v", noColor, got, plain)
				}
				if noColor != "NO_COLOR=1" && !strings.HasPrefix(got.stderr, "\033[31m✗ error: ") {
					t.Fatalf("refusal missing error role: %q", got.stderr)
				}
			}
		})
	}
}
