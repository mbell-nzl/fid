package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
	"github.com/spf13/cobra"
)

// displayEnvironmentKey carries a displayEnvironment in the root command's
// context, so tests fix the time, its zone, HOME, the XDG directories, the
// pager and the terminal.
type displayEnvironmentKey struct{}

// displayEnvironment is what human commands read beyond the ledger: the
// environment, the clock, and the terminal each destination is, if any.
type displayEnvironment struct {
	environ []string
	now     func() time.Time
	screen  func(io.Writer) *display.Screen
}

func commandDisplayEnvironment(cmd *cobra.Command) displayEnvironment {
	if environment, ok := cmd.Root().Context().Value(displayEnvironmentKey{}).(displayEnvironment); ok {
		return environment
	}
	return displayEnvironment{environ: os.Environ(), now: time.Now, screen: display.TerminalScreen}
}

// writeHuman renders human text, coloured only when stdout is a terminal,
// and writes it through a pager when that terminal is shorter than the
// text.
func writeHuman(cmd *cobra.Command, environment displayEnvironment, write func(io.Writer, display.Renderer, int) error) error {
	return newHumanOutput(cmd, environment, cmd.OutOrStdout()).page(write)
}

// humanOutput resolves one destination's display settings. Adopters use write
// for receipts, warnings, refusals and confirmation previews, and page for
// long reads. Paging is explicit so a preview cannot hide its typed-ID prompt.
type humanOutput struct {
	destination, diagnostics io.Writer
	renderer                 display.Renderer
	screen                   *display.Screen
	width                    int
	environ                  []string
}

// newHumanOutput uses destination's own terminal for both colour and width.
// Pass cmd.OutOrStdout() or cmd.ErrOrStderr(); stderr never inherits stdout's
// terminal settings. The pager's diagnostics still go to cmd.ErrOrStderr().
func newHumanOutput(cmd *cobra.Command, environment displayEnvironment, destination io.Writer) humanOutput {
	screenFor := environment.screen
	if screenFor == nil {
		screenFor = display.TerminalScreen
	}
	screen := screenFor(destination)
	return humanOutput{
		destination: destination, diagnostics: cmd.ErrOrStderr(),
		renderer: display.NewRenderer(display.IsTerminal(destination), environmentValue(environment.environ, "NO_COLOR")),
		screen:   screen, width: humanBoxWidth(screen), environ: environment.environ,
	}
}

func (output humanOutput) render(write func(io.Writer, display.Renderer, int) error) (string, error) {
	var text strings.Builder
	if err := write(&text, output.renderer, output.width); err != nil {
		return "", err
	}
	return text.String(), nil
}

func (output humanOutput) write(render func(io.Writer, display.Renderer, int) error) error {
	text, err := output.render(render)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(output.destination, text); err != nil {
		return fmt.Errorf("write human output: %w", err)
	}
	return nil
}

func (output humanOutput) page(render func(io.Writer, display.Renderer, int) error) error {
	text, err := output.render(render)
	if err != nil {
		return err
	}
	return display.Page(output.destination, output.diagnostics, output.screen, output.environ, text)
}

// humanBoxWidth uses the terminal's full width, with enough room for the
// existing labelled rows. The pager still measures rows at the actual width.
func humanBoxWidth(screen *display.Screen) int {
	if screen == nil || screen.Width <= 0 {
		return display.DefaultBoxWidth
	}
	return max(display.MinBoxWidth, screen.Width)
}

// environmentValue is name's value in environ, or "" when it is unset.
func environmentValue(environ []string, name string) string {
	value := ""
	for _, entry := range environ {
		if key, found, ok := strings.Cut(entry, "="); ok && key == name {
			value = found
		}
	}
	return value
}
