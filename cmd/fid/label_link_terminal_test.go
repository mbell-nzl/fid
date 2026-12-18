//go:build linux

package main

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/display"
)

func TestLabelLinkHouseStyleTerminal(t *testing.T) {
	t.Parallel()
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, test := range []struct {
		name    string
		args    []string
		seed    bool
		refused bool
		roles   []string
	}{
		{"empty labels", []string{"label", "list"}, false, false, []string{"\033[2m○ No labels\033[0m"}},
		{"empty links", []string{"link", "list", labelLinkFrom, "--type", "issue"}, false, false, []string{"\033[2m○ No links\033[0m"}},
		{"label add", []string{"label", "add", "new", "--actor", "human:mark", "--idempotency-key", "new"}, false, false, []string{"\033[32m✓ Created label\033[0m", "\033[35m\"new\"\033[0m"}},
		{"label list", []string{"label", "list"}, true, false, []string{"\033[35mapi\033[0m"}},
		{"link add", []string{"link", "add", labelLinkFrom, "relates_to", labelLinkTo, "--from-type", "issue", "--to-type", "issue", "--actor", "human:mark", "--idempotency-key", "new"}, false, false, []string{"\033[32m✓ Linked ", "\033[36m" + labelLinkFrom + "\033[0m", "\033[36m" + labelLinkTo + "\033[0m"}},
		{"link remove", []string{"link", "remove", labelLinkFrom, "blocks", labelLinkTo, "--from-type", "issue", "--to-type", "issue", "--actor", "human:mark", "--idempotency-key", "remove"}, true, false, []string{"\033[32m✓ Removed link ", "\033[36m" + labelLinkFrom + "\033[0m", "\033[36m" + labelLinkTo + "\033[0m"}},
		{"link list", []string{"link", "list", labelLinkFrom, "--type", "issue"}, true, false, []string{"\033[36m" + labelLinkTo + "\033[0m"}},
		{"label refusal", []string{"label", "add", "api", "--actor", "human:mark", "--idempotency-key", "duplicate"}, true, true, []string{"\033[31m✗ error: entity already exists\033[0m"}},
		{"link refusal", []string{"link", "list", "FID-missing", "--type", "issue"}, false, true, []string{"\033[31m✗ error: issue was not found\033[0m"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := labelLinkFixture(t)
			if test.seed {
				lifecycleResult(t, f.run("--json", "label", "add", "api", "--colour", "#ff0000", "--actor", "human:mark", "--idempotency-key", "seed-label"), "label.add")
				lifecycleResult(t, f.run("--json", "link", "add", labelLinkFrom, "blocks", labelLinkTo, "--from-type", "issue", "--to-type", "issue", "--actor", "human:mark", "--idempotency-key", "seed-link"), "link.add")
			}
			plain := f.run(test.args...)
			for _, transport := range []struct {
				name    string
				screen  *display.Screen
				noColor string
				colour  bool
			}{
				{"pipe with stderr terminal", nil, "", false},
				{"terminal", &display.Screen{Width: 72, Height: 200}, "", true},
				{"NO_COLOR", &display.Screen{Width: 72, Height: 200}, "NO_COLOR=1", false},
				{"empty NO_COLOR", &display.Screen{Width: 72, Height: 200}, "NO_COLOR=", true},
			} {
				stdout, readOut := humanTestDestination(t, transport.screen)
				stderr, readErr := humanTestDestination(t, &display.Screen{Width: 72, Height: 200})
				cmd := newRootCommandAt(f.workspace)
				cmd.SetOut(stdout)
				cmd.SetErr(stderr)
				cmd.SetArgs(test.args)
				cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
					environ: []string{"PAGER=cat", "XDG_CONFIG_HOME=" + f.configHome, transport.noColor}, screen: display.TerminalScreen,
				}))
				err := cmd.Execute()
				out, diagnostics := readOut(), readErr()
				if (err != nil) != test.refused || ansi.ReplaceAllString(out, "") != plain.stdout || ansi.ReplaceAllString(diagnostics, "") != plain.stderr {
					t.Fatalf("%s: stdout %q, stderr %q, error %v; want %#v", transport.name, out, diagnostics, err, plain)
				}
				text := out
				colour := transport.colour
				if test.refused {
					text, colour = diagnostics, transport.noColor != "NO_COLOR=1"
				}
				if !colour {
					if strings.ContainsRune(text, '\x1b') {
						t.Fatalf("%s contains ANSI: %q", transport.name, text)
					}
					continue
				}
				for _, role := range test.roles {
					if !strings.Contains(text, role) {
						t.Fatalf("%s missing role %q: %q", transport.name, role, text)
					}
				}
			}
		})
	}
}

func TestLabelLinkHouseStyleWrappedTerminal(t *testing.T) {
	t.Parallel()
	f := labelLinkFixture(t)
	from, to := "FID-1234567890123456789", "FID-9876543210987654321"
	f.seed([]readyCommandRow{
		statusTask(from, "Long source", "todo", nil, nil, nil),
		statusTask(to, "Long destination", "todo", nil, nil, nil),
	}, nil)
	f.screen = &display.Screen{Width: 53, Height: 200}
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, args := range [][]string{
		{"label", "add", strings.Repeat("Every word ", 10) + "\u0085end", "--actor", "human:mark", "--idempotency-key", "long"},
		{"label", "list"},
		{"link", "add", from, "blocks", to, "--from-type", "issue", "--to-type", "issue", "--actor", "human:mark", "--idempotency-key", "add"},
		{"link", "remove", from, "blocks", to, "--from-type", "issue", "--to-type", "issue", "--actor", "human:mark", "--idempotency-key", "remove"},
	} {
		plain := f.run(args...)
		if plain.err != nil || plain.stderr != "" || strings.Count(plain.stdout, "\n") < 2 {
			t.Fatalf("long command = %#v, want a wrapped success", plain)
		}
		for _, noColor := range []string{"", "NO_COLOR=1"} {
			height := 1 // Multi-line receipts must not invoke the failing pager.
			if args[1] == "list" {
				height = 200
			}
			stdout, readOut := humanTestDestination(t, &display.Screen{Width: 53, Height: height})
			stderr, readErr := humanTestDestination(t, nil)
			cmd := newRootCommandAt(f.workspace)
			cmd.SetOut(stdout)
			cmd.SetErr(stderr)
			cmd.SetArgs(args)
			cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
				environ: []string{"PAGER=exit 99", "XDG_CONFIG_HOME=" + f.configHome, noColor}, screen: display.TerminalScreen,
			}))
			err := cmd.Execute()
			out, diagnostics := readOut(), readErr()
			if err != nil || diagnostics != "" || ansi.ReplaceAllString(out, "") != plain.stdout || (strings.ContainsRune(out, '\x1b') != (noColor == "")) {
				t.Fatalf("wrapped terminal: stdout %q, stderr %q, error %v; want %#v", out, diagnostics, err, plain)
			}
		}
	}
}
