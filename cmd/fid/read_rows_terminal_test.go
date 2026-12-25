//go:build linux

package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
)

func TestReadRowsTerminalRoles(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		args []string
		role string
	}{
		{"get ID", []string{"issue", "get", "FID-71a0c2"}, "\033[36mFID-71a0c2\033[0m"},
		{"list IDs", []string{"issue", "list"}, "\033[36m" + terminalEpic + "\033[0m"},
		{"cancelled row", []string{"issue", "get", "FID-bb01b2"}, "\033[2m✗ \033[0m\033[36mFID-bb01b2\033[0m\033[2m  Stopped"},
		{"wrapped cancelled row", []string{"issue", "get", "FID-bb01b2"}, "\033[2m" + strings.Repeat(" ", 14) + "FID-bb01b2\033[0m"},
		{"criterion ordinal", []string{"issue", "ac", "list", "FID-71a0c2"}, "\033[35m1. \033[0m"},
		{"activity clock", []string{"activity", "list"}, "\033[2m2026-11-07 22:00  \033[0m"},
		{"empty issues", []string{"issue", "list", "--label", "missing"}, "\033[2m○ No matching issues\033[0m"},
		{"empty criteria", []string{"issue", "ac", "list", "FID-9f13aa"}, "\033[2m○ No acceptance criteria\033[0m"},
		{"empty activity", []string{"activity", "list", "--event", "comment-added"}, "\033[2m○ No matching activity\033[0m"},
		{"refusal", []string{"issue", "get", "FID-missing"}, "\033[31m✗ error: issue was not found\033[0m"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := readRowsFixture(t)
			if test.name == "wrapped cancelled row" {
				// The issue's own ID appears in its title's continuation.
				startSQL(t, f, "UPDATE issues SET title = '"+strings.Repeat("x", 47)+" FID-bb01b2' WHERE id = 'FID-bb01b2'")
			}
			for _, noColor := range []string{"", "NO_COLOR=1"} {
				stdout, readOut := humanTestDestination(t, &display.Screen{Width: 72, Height: 200})
				stderr, readErr := humanTestDestination(t, &display.Screen{Width: 72, Height: 200})
				cmd := newRootCommandAt(f.workspace)
				cmd.SetOut(stdout)
				cmd.SetErr(stderr)
				cmd.SetArgs(test.args)
				cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
					environ: []string{"PAGER=cat", "XDG_CONFIG_HOME=" + f.configHome, noColor},
					now:     func() time.Time { return statusNow }, screen: display.TerminalScreen,
				}))
				err := cmd.Execute()
				out, diagnostics := readOut(), readErr()
				if (err != nil) != (test.name == "refusal") {
					t.Fatalf("execute = %v, stderr %q", err, diagnostics)
				}
				combined := out + diagnostics
				if noColor == "" {
					if !strings.Contains(combined, test.role) {
						t.Fatalf("terminal text = %q, missing semantic role %q", combined, test.role)
					}
				} else if strings.ContainsRune(combined, '\x1b') {
					t.Fatalf("NO_COLOR text contains ANSI: %q", combined)
				} else if plain := f.run(test.args...); out != plain.stdout || diagnostics != plain.stderr {
					t.Fatalf("NO_COLOR changed content: %q, %q; want %#v", out, diagnostics, plain)
				}
			}
		})
	}
}
