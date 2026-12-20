//go:build linux

// Opening a pseudo-terminal takes Linux's ioctls; CI runs on Linux.

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
	"golang.org/x/sys/unix"
)

// fidProcess is what fid, run as a process of its own, wrote to stdout,
// with a terminal's "\r\n" read as "\n", and, when its pager ran, what the
// pager read and the pager's environment.
type fidProcess struct {
	stdout, paged, pagerEnviron string
	pagerRan                    bool
	started, finished           time.Time
}

// On a real terminal, fid measures the screen itself: status and show page
// text taller than the terminal, and print text that fits at its width.
// The commands run as fid, with fid's own environment.
func TestStatusAndShowPageOnARealTerminal(t *testing.T) {
	t.Parallel()
	fixture, record := newPagerFixture(t)
	// fid reads the real clock, so the backup's age is fixed from it.
	fixture.writeRecordAt(time.Now(), statusRecordLine{"pushed", 3*time.Hour + 30*time.Minute, ""})
	colour := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, args := range [][]string{{"status"}, {"show", "FID-e3a1c0"}} {
		comparable := func(output string, process fidProcess) string {
			plain := colour.ReplaceAllString(output, "")
			if args[0] == "status" {
				var err error
				plain, err = normalizePagerStatusDate(plain, process.started, process.finished)
				if err != nil {
					t.Fatal(err)
				}
			}
			return plain
		}
		piped := runFIDProcess(t, fixture, record, nil, args...)
		if piped.pagerRan || piped.stdout == "" || strings.Contains(piped.stdout, "\033") {
			t.Fatalf("%v piped printed %q, pager ran %v; want plain text printed", args, piped.stdout, piped.pagerRan)
		}
		assertTerminalBox(t, piped.stdout, display.DefaultBoxWidth)
		short, tall := display.Screen{Width: 80, Height: 8}, display.Screen{Width: 80, Height: 60}
		fits := runFIDProcess(t, fixture, record, &tall, args...)
		if fits.pagerRan || !colour.MatchString(fits.stdout) {
			t.Fatalf("%v on an 80x60 terminal printed %q, pager ran %v; want the text in colour printed", args, fits.stdout, fits.pagerRan)
		}
		assertTerminalBox(t, fits.stdout, tall.Width)
		paged := runFIDProcess(t, fixture, record, &short, args...)
		environ := strings.Split(paged.pagerEnviron, "\n")
		if !paged.pagerRan || paged.stdout != "" || comparable(paged.paged, paged) != comparable(fits.stdout, fits) ||
			!colour.MatchString(paged.paged) || !slices.Contains(environ, "LESS=FRX") {
			t.Fatalf("%v on an 80x8 terminal printed %q and paged %q (pager ran %v) with environment %q; want the text in colour paged with LESS=FRX, as on the taller terminal:\n%s",
				args, paged.stdout, paged.paged, paged.pagerRan, environ, fits.stdout)
		}
	}
}

func TestUsageReportNeverPagesOnARealTerminal(t *testing.T) {
	t.Parallel()
	fixture, record := newPagerFixture(t)
	screen := display.Screen{Width: 80, Height: 2}
	result := runFIDProcess(t, fixture, record, &screen, "usage", "report")
	if result.pagerRan {
		t.Fatalf("usage report invoked PAGER: stdout=%q, paged=%q", result.stdout, result.paged)
	}
	for _, want := range []string{"Token usage · completed tasks", "No matching completed tasks with usage", "Median tokens per task", "0 tasks"} {
		if !strings.Contains(result.stdout, want) {
			t.Fatalf("usage report stdout missing %q: %q", want, result.stdout)
		}
	}
	if strings.Count(result.stdout, "\n") <= screen.Height {
		t.Fatalf("report must be taller than the terminal: %q", result.stdout)
	}
}

// runFIDProcess runs fid in fixture's project as a process of its own,
// stdout a terminal of screen's size or, when screen is nil, a pipe. fid's
// environment is the test's, with the fixture's HOME, user config, PATH and
// PAGER, and without LESS or NO_COLOR.
func runFIDProcess(t *testing.T, fixture *statusFixture, record string, screen *display.Screen, args ...string) fidProcess {
	t.Helper()
	for _, path := range []string{record, record + ".env"} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, executable, args...)
	command.Dir = fixture.workspace
	command.Env = []string{runAsFIDVariable + "=1"}
	for _, entry := range os.Environ() {
		if key, _, _ := strings.Cut(entry, "="); key != "LESS" && key != "NO_COLOR" {
			command.Env = append(command.Env, entry)
		}
	}
	// Later entries win: the fixture's PATH and PAGER among them.
	command.Env = append(command.Env, append([]string{"HOME=" + fixture.home, "XDG_CONFIG_HOME=" + fixture.configHome}, fixture.environ...)...)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	started := time.Now()
	if screen == nil {
		err = command.Run()
	} else {
		leader, follower := openTerminal(t, *screen)
		command.Stdout = follower
		reached := make(chan []byte, 1)
		go func() {
			// Reading fails, with EIO, once fid and its pager have closed
			// the terminal and everything they wrote has been read.
			read, _ := io.ReadAll(leader)
			reached <- read
		}()
		err = command.Start()
		// fid holds the terminal now; closing ours lets the read end.
		_ = follower.Close()
		if err == nil {
			err = command.Wait()
		}
		stdout.Write(bytes.ReplaceAll(<-reached, []byte("\r\n"), []byte("\n")))
	}
	if err != nil || stderr.Len() != 0 {
		t.Fatalf("fid %v = %v, stderr %q", args, err, stderr.String())
	}
	result := fidProcess{stdout: stdout.String(), started: started, finished: time.Now()}
	if paged, err := os.ReadFile(record); err == nil {
		environ, err := os.ReadFile(record + ".env")
		if err != nil {
			t.Fatal(err)
		}
		result.paged, result.pagerEnviron, result.pagerRan = string(paged), string(environ), true
	}
	return result
}

// Check each process's local date before removing that volatile header field
// from comparisons. Dates elsewhere in the output remain significant.
func normalizePagerStatusDate(output string, started, finished time.Time) (string, error) {
	header, _, _ := strings.Cut(output, "\n")
	datePattern := regexp.MustCompile(` (\d{4}-\d{2}-\d{2}) ╮$`)
	match := datePattern.FindStringSubmatch(header)
	if !strings.HasPrefix(header, "╭ fid status ") || len(match) != 2 {
		return "", fmt.Errorf("missing status header date: %q", header)
	}
	date := match[1]
	if _, err := time.Parse(time.DateOnly, date); err != nil || date < started.Format(time.DateOnly) || date > finished.Format(time.DateOnly) {
		return "", fmt.Errorf("status header date %q outside process interval %s to %s", date, started, finished)
	}
	return strings.Replace(header, " "+date+" ╮", " YYYY-MM-DD ╮", 1) + strings.TrimPrefix(output, header), nil
}

func TestPagerStatusComparisonAcrossLocalMidnight(t *testing.T) {
	t.Parallel()
	zone := time.FixedZone("test-local", 13*60*60)
	before := time.Date(2026, 12, 8, 23, 59, 59, 0, zone)
	after := before.Add(2 * time.Second)
	render := func(date string) string {
		return display.TopBorder("fid status", date, 72) + "\nbody date 2026-12-08 stays\n"
	}
	for _, test := range []struct {
		name, date string
		start, end time.Time
		valid      bool
	}{
		{"before midnight", "2026-12-08", before, before, true},
		{"after midnight", "2026-12-09", after, after, true},
		{"crossing process", "2026-12-08", before, after, true},
		{"stale date", "2026-12-07", before, after, false},
		{"future date", "2026-12-10", before, after, false},
		{"invalid date", "2026-12-32", before, after, false},
		{"missing date", "", before, after, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := normalizePagerStatusDate(render(test.date), test.start, test.end)
			if (err == nil) != test.valid {
				t.Fatalf("normalize = %q, %v; valid %v", got, err, test.valid)
			}
			if test.valid && got != render("YYYY-MM-DD") {
				t.Fatalf("comparison text = %q, want %q", got, render("YYYY-MM-DD"))
			}
		})
	}
}

// openTerminal opens a pseudo-terminal of screen's size: a process writes
// to follower, and what reaches the screen is read from leader.
func openTerminal(t *testing.T, screen display.Screen) (leader, follower *os.File) {
	t.Helper()
	leader, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("open a pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { _ = leader.Close() })
	if err := unix.IoctlSetPointerInt(int(leader.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatalf("unlock the pseudo-terminal: %v", err)
	}
	number, err := unix.IoctlGetUint32(int(leader.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatalf("number the pseudo-terminal: %v", err)
	}
	follower, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("open the pseudo-terminal's follower: %v", err)
	}
	t.Cleanup(func() { _ = follower.Close() })
	size := unix.Winsize{Row: uint16(screen.Height), Col: uint16(screen.Width)}
	if err := unix.IoctlSetWinsize(int(follower.Fd()), unix.TIOCSWINSZ, &size); err != nil {
		t.Fatalf("size the pseudo-terminal: %v", err)
	}
	return leader, follower
}
