//go:build linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
)

func runDecisionStyle(t *testing.T, f *statusFixture, action, answer, noColor string, outScreen, errScreen *display.Screen, extra ...string) commandExecutionResult {
	t.Helper()
	directory := t.TempDir()
	pager, record := filepath.Join(directory, "pager.sh"), filepath.Join(directory, "paged")
	if err := os.WriteFile(pager, []byte("printf paged > \"$PAGER_RECORD\"\n/bin/cat\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, readOut := humanTestDestination(t, outScreen)
	stderr, readErr := humanTestDestination(t, errScreen)
	cmd := newRootCommandAt(f.workspace)
	for _, child := range cmd.Commands() {
		if child.Name() == action {
			cmd.RemoveCommand(child)
		}
	}
	// Real terminal admission is covered by the public terminal boundary tests.
	// Inject admission here so display's nonterminal fallback can be exercised.
	terminal := func(any) bool { return true }
	if action == "approve" {
		cmd.AddCommand(newApproveCommandWithTerminal(terminal))
	} else {
		cmd.AddCommand(newWaiveCommandWithTerminal(terminal))
	}
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetIn(strings.NewReader(answer))
	args := []string{action, "FID-9f13aa", "--actor", "human:mark", "--reason", "Reviewed the full change"}
	if action == "waive" {
		args = append(args, "--lane", "routine")
	}
	cmd.SetArgs(append(args, extra...))
	now := f.clock
	if now == nil {
		now = time.Now
	}
	cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
		environ: []string{"PAGER=/bin/sh " + pager, "PAGER_RECORD=" + record, "XDG_CONFIG_HOME=" + f.configHome, noColor},
		now:     now, screen: display.TerminalScreen,
	}))
	err := cmd.Execute()
	if _, statErr := os.Stat(record); !os.IsNotExist(statErr) {
		t.Fatalf("decision output invoked the pager: %v", statErr)
	}
	return commandExecutionResult{stdout: readOut(), stderr: readErr(), err: err}
}

func TestDecisionPreviewStyle(t *testing.T) {
	t.Parallel()
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, action := range []string{"approve", "waive"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			for _, transport := range []struct {
				name, noColor string
				out, err      *display.Screen
				colour        bool
				width         int
			}{
				{"pipes", "", nil, nil, false, 72},
				{"below floor", "", nil, &display.Screen{Width: 20, Height: 1}, true, 53},
				{"wide", "", nil, &display.Screen{Width: 160, Height: 1}, true, 160},
				{"stderr terminal", "", nil, &display.Screen{Width: 53, Height: 1}, true, 53},
				{"NO_COLOR", "NO_COLOR=1", &display.Screen{Width: 160, Height: 1}, &display.Screen{Width: 53, Height: 1}, false, 53},
				{"empty NO_COLOR", "NO_COLOR=", &display.Screen{Width: 160, Height: 1}, &display.Screen{Width: 53, Height: 1}, true, 53},
			} {
				t.Run(transport.name, func(t *testing.T) {
					t.Parallel()
					f := reviewFixture(t)
					run := func(answer string, extra ...string) commandExecutionResult {
						return runDecisionStyle(t, f, action, answer, transport.noColor, transport.out, transport.err, extra...)
					}
					for _, answer := range []string{"no\n", "FID-9f13aa"} {
						before := reviewProjection(t, f)
						got := run(answer)
						plain := ansi.ReplaceAllString(got.stderr, "")
						cancel := "Approval cancelled; nothing recorded"
						if action == "waive" {
							cancel = "Waiver cancelled; nothing recorded"
						}
						if got.err != nil || got.stdout != "" || reviewProjection(t, f) != before || !strings.HasSuffix(plain, "\n○ "+cancel+"\n") {
							t.Fatalf("cancellation changed behaviour: %#v", got)
						}
						if transport.colour && !strings.Contains(got.stderr, "\033[2m○ ") {
							t.Fatalf("cancellation lost muted role: %q", got.stderr)
						}
					}
					got := run("FID-9f13aa\n", "--idempotency-key", "style")
					prompt := ansi.ReplaceAllString(got.stderr, "")
					if got.err != nil || !strings.HasPrefix(prompt, "╭") || !strings.HasSuffix(prompt, display.BottomBorder(transport.width)+"\nType FID-9f13aa to "+action+": ") {
						t.Fatalf("preview lost frame/width/prompt: %#v", got)
					}
					if strings.ContainsRune(got.stderr, '\x1b') != transport.colour {
						t.Fatalf("wrong stderr colour: %q", got.stderr)
					}
					verb := "Approved"
					if action == "waive" {
						verb = "Waived"
					}
					want := "✓ " + verb + " FID-9f13aa · decision PDN-<new>\n"
					if plain := personDecisionID.ReplaceAllString(ansi.ReplaceAllString(got.stdout, ""), "PDN-<new>"); plain != want {
						t.Fatalf("receipt = %q, want %q", plain, want)
					}
					if colour := transport.out != nil && transport.colour; strings.ContainsRune(got.stdout, '\x1b') != colour || colour && !strings.HasPrefix(got.stdout, "\033[32m✓ ") {
						t.Fatalf("wrong stdout colour: %q", got.stdout)
					}
					before := reviewProjection(t, f)
					if retry := run("", "--idempotency-key", "style"); retry.err != nil || retry.stderr != "" || retry.stdout != got.stdout || reviewProjection(t, f) != before {
						t.Fatalf("retry changed behaviour: %#v", retry)
					}
					if refused := run("", "--actor", "agent:builder"); refused.err == nil || refused.stdout != "" || !strings.Contains(ansi.ReplaceAllString(refused.stderr, ""), "authority-denied") || reviewProjection(t, f) != before {
						t.Fatalf("refusal changed behaviour: %#v", refused)
					}
				})
			}
		})
	}
}

func TestDecisionShortHelp(t *testing.T) {
	t.Parallel()
	for _, short := range []string{newApproveCommandWithTerminal(nil).Short, newWaiveCommandWithTerminal(nil).Short} {
		if strings.HasSuffix(short, ".") {
			t.Errorf("one-line help ends with a full stop: %q", short)
		}
	}
}
