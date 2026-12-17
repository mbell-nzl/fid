//go:build linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/display"
	"github.com/spf13/cobra"
)

func TestHumanOutputUsesEachDestination(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name           string
		stdout, stderr *display.Screen
		environ        []string
		out, err       string
	}{
		{"pipes", nil, nil, nil, "72:text\n", "72:text\n"},
		{"stderr terminal", nil, &display.Screen{Width: 113, Height: 40}, nil, "72:text\n", "113:\033[33mtext\033[0m\n"},
		{"stdout terminal", &display.Screen{Width: 140, Height: 40}, nil, nil, "140:\033[33mtext\033[0m\n", "72:text\n"},
		{"different terminals", &display.Screen{Width: 140, Height: 40}, &display.Screen{Width: 60, Height: 30}, nil,
			"140:\033[33mtext\033[0m\n", "60:\033[33mtext\033[0m\n"},
		{"floor and no cap", &display.Screen{Width: 20, Height: 40}, &display.Screen{Width: 240, Height: 40}, nil,
			"53:\033[33mtext\033[0m\n", "240:\033[33mtext\033[0m\n"},
		{"unknown size still colours a terminal", nil, &display.Screen{}, nil, "72:text\n", "72:\033[33mtext\033[0m\n"},
		{"NO_COLOR", &display.Screen{Width: 140, Height: 40}, &display.Screen{Width: 60, Height: 40}, []string{"NO_COLOR=false"},
			"140:text\n", "60:text\n"},
		{"empty NO_COLOR", nil, &display.Screen{Width: 80, Height: 40}, []string{"NO_COLOR=1", "NO_COLOR="},
			"72:text\n", "80:\033[33mtext\033[0m\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			stdout, readOut := humanTestDestination(t, test.stdout)
			stderr, readErr := humanTestDestination(t, test.stderr)
			cmd := &cobra.Command{}
			cmd.SetOut(stdout)
			cmd.SetErr(stderr)
			environment := displayEnvironment{environ: test.environ, screen: display.TerminalScreen}
			for _, destination := range []io.Writer{cmd.OutOrStdout(), cmd.ErrOrStderr()} {
				output := newHumanOutput(cmd, environment, destination)
				if err := output.write(func(w io.Writer, r display.Renderer, width int) error {
					_, err := fmt.Fprintf(w, "%d:%s\n", width, r.Colorize(display.RoleWarning, "text"))
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			if out, err := readOut(), readErr(); out != test.out || err != test.err {
				t.Fatalf("stdout = %q, stderr = %q; want %q, %q", out, err, test.out, test.err)
			}
		})
	}
}

func humanTestDestination(t *testing.T, screen *display.Screen) (io.Writer, func() string) {
	t.Helper()
	if screen == nil {
		buffer := &bytes.Buffer{}
		return buffer, buffer.String
	}
	leader, follower := openTerminal(t, *screen)
	return follower, func() string {
		_ = follower.Close()
		text, _ := io.ReadAll(leader) // A closed pseudo-terminal ends with EIO.
		return strings.ReplaceAll(string(text), "\r\n", "\n")
	}
}

func TestHumanOutputPagesOnlyWhenRequested(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		screen *display.Screen
		page   bool
		paged  bool
	}{
		{"long read", &display.Screen{Width: 80, Height: 1}, true, true},
		{"fits", &display.Screen{Width: 80, Height: 20}, true, false},
		{"pipe", nil, true, false},
		{"preview never pages", &display.Screen{Width: 80, Height: 1}, false, false},
		{"receipt never pages", &display.Screen{Width: 80, Height: 1}, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			// The fake pager writes only to this test's temporary directory.
			directory := t.TempDir()
			script := filepath.Join(directory, "pager.sh")
			record := filepath.Join(directory, "paged")
			if err := os.WriteFile(script, []byte("cat > \"$PAGER_RECORD\"\nprintf pager-diagnostic >&2\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			environment := displayEnvironment{
				environ: []string{"PATH=" + os.Getenv("PATH"), "XDG_CONFIG_HOME=" + directory, "PAGER=/bin/sh " + script, "PAGER_RECORD=" + record},
				screen:  func(io.Writer) *display.Screen { return test.screen },
			}
			output := newHumanOutput(cmd, environment, cmd.OutOrStdout())
			text := "first line\nsecond line\n"
			render := func(w io.Writer, _ display.Renderer, _ int) error {
				_, err := io.WriteString(w, text)
				return err
			}
			write := output.write
			if test.page {
				write = output.page
			}
			if err := write(render); err != nil {
				t.Fatal(err)
			}
			paged, err := os.ReadFile(record)
			if test.paged {
				if err != nil || string(paged) != text || stdout.Len() != 0 || stderr.String() != "pager-diagnostic" {
					t.Fatalf("paged %q (%v), stdout %q, stderr %q", paged, err, stdout.String(), stderr.String())
				}
			} else if !errors.Is(err, os.ErrNotExist) || stdout.String() != text || stderr.Len() != 0 {
				t.Fatalf("direct output %q, stderr %q, pager record error %v", stdout.String(), stderr.String(), err)
			}
		})
	}
}

func TestHumanOutputPropagatesErrors(t *testing.T) {
	t.Parallel()
	want := errors.New("render failed")
	for _, page := range []bool{false, true} {
		cmd := &cobra.Command{}
		var buffer bytes.Buffer
		cmd.SetOut(&buffer)
		output := newHumanOutput(cmd, displayEnvironment{screen: display.TerminalScreen}, &buffer)
		write := output.write
		if page {
			write = output.page
		}
		err := write(func(w io.Writer, _ display.Renderer, _ int) error {
			if _, err := io.WriteString(w, "partial"); err != nil {
				return err
			}
			return want
		})
		if !errors.Is(err, want) || buffer.Len() != 0 {
			t.Fatalf("page=%v: error %v, output %q; want render error and no partial output", page, err, buffer.String())
		}
	}
}
