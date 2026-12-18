//go:build linux

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/display"
	"github.com/spf13/cobra"
)

func TestIssueReceiptTerminalRoles(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name           string
		stdout, stderr *display.Screen
		environ        []string
		colour         bool
	}{
		{"pipe", nil, nil, nil, false},
		{"stderr terminal only", nil, &display.Screen{Width: 53, Height: 1}, nil, false},
		{"terminal", &display.Screen{Width: 80, Height: 1}, nil, nil, true},
		{"NO_COLOR", &display.Screen{Width: 80, Height: 1}, nil, []string{"NO_COLOR=1"}, false},
		{"empty NO_COLOR", &display.Screen{Width: 80, Height: 1}, nil, []string{"NO_COLOR="}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stdout, readOut := humanTestDestination(t, test.stdout)
			stderr, readErr := humanTestDestination(t, test.stderr)
			cmd := &cobra.Command{}
			cmd.SetOut(stdout)
			cmd.SetErr(stderr)
			cmd.SetContext(context.WithValue(context.Background(), displayEnvironmentKey{}, displayEnvironment{
				environ: append(test.environ, "PAGER=exit 99"), screen: display.TerminalScreen,
			}))
			if err := writeIssueReceipt(cmd, "Added label", "FID-task", `"api"`, display.RoleLabel); err != nil {
				t.Fatal(err)
			}
			want := "✓ Added label FID-task · \"api\"\n"
			if test.colour {
				want = "\033[32m✓ Added label \033[0m\033[36mFID-task\033[0m\033[32m · \033[0m\033[35m\"api\"\033[0m\n"
			}
			if got, err := readOut(), readErr(); got != want || err != "" {
				t.Fatalf("stdout = %q, stderr = %q; want %q and empty stderr", got, err, want)
			}
		})
	}
}

func TestIssueReceiptColoursWrappedSuccess(t *testing.T) {
	t.Parallel()
	stdout, readOut := humanTestDestination(t, &display.Screen{Width: 53, Height: 1})
	cmd := &cobra.Command{}
	cmd.SetOut(stdout)
	var stderr bytes.Buffer
	cmd.SetErr(&stderr)
	cmd.SetContext(context.WithValue(context.Background(), displayEnvironmentKey{}, displayEnvironment{
		environ: []string{"PAGER=exit 99"}, screen: display.TerminalScreen,
	}))
	if err := writeIssueReceipt(cmd, "Moved", "FID-task", strings.Repeat("Keep all evidence ", 4)+"\x1b[2J", display.RoleSuccess); err != nil {
		t.Fatal(err)
	}
	got := readOut()
	if stderr.Len() != 0 || !strings.Contains(got, "\033[32m✓ Moved ") || !strings.Contains(got, "\033[36mFID-task\033[0m") || !strings.Contains(got, `\u001b[2J`) {
		t.Fatalf("coloured receipt lost roles or escaped evidence: %q", got)
	}
	for index, line := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
		if display.VisibleWidth(line) > 53 || index > 0 && !strings.HasPrefix(line, "  \033[32m") {
			t.Fatalf("wrapped success lost width or role: %q", line)
		}
	}
}
