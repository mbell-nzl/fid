//go:build linux

package main

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/checkrun"
	"github.com/mbell-nzl/fid/internal/checkrun/checkslots"
	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/donework"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/spf13/cobra"
)

func runCheckDoneTerminal(t *testing.T, f *statusFixture, run github.Runner, args []string, outScreen, errScreen *display.Screen, noColor string) commandExecutionResult {
	t.Helper()
	stdout, readOut := humanTestDestination(t, outScreen)
	stderr, readErr := humanTestDestination(t, errScreen)
	cmd := newRootCommandAt(f.workspace)
	old, _, err := cmd.Find([]string{"done"})
	if err != nil {
		t.Fatal(err)
	}
	cmd.RemoveCommand(old)
	cmd.AddCommand(newDoneCommand(run))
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
	err = cmd.Execute()
	return commandExecutionResult{stdout: readOut(), stderr: readErr(), err: err}
}

func TestCheckHouseStyleTerminal(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name, mode, summary, colour string
		exit                        int
	}{
		{"passed", "pass", "✓ lean passed · counts for hand-off", "32", 0},
		{"failed", "fail", "✗ lean failed", "31", 8},
		{"unqualified", "pass", "⚠ lean passed, but doesn't count:", "33", 4},
		{"empty", "", "✓ No checks required for Standard", "32", 0},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			f := leanJourneyFixture(t, leanHelperDefinition(t, row.mode, "1m", []string{"coverage.out"}))
			if row.name == "unqualified" {
				writeBackupTestFile(t, f.workspace+"/dirty", "dirty")
			}
			args := []string{"check", "--hold", "HLD-aaaaaa", "--actor", "agent:claude-builder", "--idempotency-key", "style"}
			if row.name != "empty" {
				args = append(args, "lean")
			}
			for _, transport := range []struct {
				name, noColor string
				screen        *display.Screen
				colour        bool
			}{
				{"pipe", "", nil, false},
				{"terminal", "", &display.Screen{Width: 72, Height: 1}, true},
				{"NO_COLOR", "NO_COLOR=1", &display.Screen{Width: 72, Height: 1}, false},
				{"empty NO_COLOR", "NO_COLOR=", &display.Screen{Width: 72, Height: 1}, true},
			} {
				// Distinct keys exercise real child streaming on each transport.
				args[6] = "style-" + transport.name
				got := runCheckDoneTerminal(t, f, nil, args, transport.screen, &display.Screen{Width: 160, Height: 1}, transport.noColor)
				plain := regexp.MustCompile("\033\\[[0-9;]*m").ReplaceAllString(got.stdout, "")
				if commandStyleExit(got.err) != row.exit || !strings.Contains(plain, row.summary) || strings.ContainsRune(got.stdout, '\x1b') != transport.colour {
					t.Fatalf("%s: %#v, want %q, exit %d, colour %v", transport.name, got, row.summary, row.exit, transport.colour)
				}
				if transport.colour && !strings.Contains(got.stdout, "\033["+row.colour+"m"+strings.Fields(row.summary)[0]) {
					t.Fatalf("%s: missing result role: %q", transport.name, got.stdout)
				}
				if row.name != "empty" && !strings.Contains(plain, "● Checking lean…\n") {
					t.Fatalf("lost progress: %q", plain)
				}
				child := "check output\\u001b[31m\n"
				if row.mode == "fail" {
					child = "check failed\n"
				}
				if row.name != "empty" && strings.Contains(plain, child) != (transport.screen != nil) {
					t.Fatalf("%s: child streaming changed: %q", transport.name, plain)
				}
				if row.exit == 0 && got.stderr != "" || row.exit != 0 && !strings.Contains(got.stderr, "✗ error:") {
					t.Fatalf("%s: stderr contract: %#v", transport.name, got)
				}
			}
		})
	}
}

func TestDoneHouseStyleTerminal(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"task", "epic", "empty", "refused"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, task, hold := doneBuildFixture(t, "routine", false)
			args := []string{"done", "--actor", "agent:finisher"}
			want, role, exit := "○ No tasks in review to reconcile\n", "2", 0
			var runner github.Runner
			switch name {
			case "task":
				lifecycleResult(t, f.run(append([]string{"--json"}, doneHandoffArgs(hold)...)...), "task.handoff")
				runner = doneRunner(t, doneFacts(t, f, task), nil)
				args = append(args, task, "--idempotency-key", "style")
				want, role = "✓ Completed "+task+" · merged with CI green\n", "32"
			case "epic":
				f, task = newEpicCancellationFixture(t)
				f.clock = time.Now
				approveTestEpic(t, f, task)
				args = []string{"done", task, "--actor", "human:mark", "--reason", "All work finished", "--idempotency-key", "style"}
				want, role = "✓ Closed "+task+" · All work finished\n", "32"
			case "refused":
				args = append(args, task)
				want, role, exit = "", "31", 4
			}
			for _, noColor := range []string{"", "NO_COLOR=1", "NO_COLOR="} {
				got := runCheckDoneTerminal(t, f, runner, args, &display.Screen{Width: 72, Height: 1}, &display.Screen{Width: 160, Height: 1}, noColor)
				if commandStyleExit(got.err) != exit || regexp.MustCompile("\033\\[[0-9;]*m").ReplaceAllString(got.stdout, "") != want {
					t.Fatalf("%s: %#v, want %q and exit %d", noColor, got, want, exit)
				}
				text := got.stdout
				if name == "refused" {
					text = got.stderr
				} else if got.stderr != "" {
					t.Fatalf("unexpected stderr: %q", got.stderr)
				}
				if strings.ContainsRune(text, '\x1b') != (noColor != "NO_COLOR=1") || noColor != "NO_COLOR=1" && !strings.HasPrefix(text, "\033["+role+"m") {
					t.Fatalf("%s: missing %s role or NO_COLOR ignored: %q", noColor, role, text)
				}
				if noColor != "NO_COLOR=1" && (name == "task" || name == "epic") && !strings.Contains(text, "\033[36m"+task+"\033[0m") {
					t.Fatalf("missing ID role: %q", text)
				}
			}
		})
	}
}

func commandStyleExit(err error) int {
	if err == nil {
		return 0
	}
	return cli.ExitCode(err)
}

func TestCheckHouseStyleCallbackStreams(t *testing.T) {
	t.Parallel()
	for _, transport := range []struct {
		name, noColor string
		out, err      *display.Screen
	}{
		{"stderr terminal", "", nil, &display.Screen{Width: 53, Height: 1}},
		{"stdout terminal", "", &display.Screen{Width: 160, Height: 1}, nil},
		{"NO_COLOR", "NO_COLOR=1", &display.Screen{Width: 53, Height: 1}, &display.Screen{Width: 160, Height: 1}},
	} {
		t.Run(transport.name, func(t *testing.T) {
			t.Parallel()
			stdout, readOut := humanTestDestination(t, transport.out)
			stderr, readErr := humanTestDestination(t, transport.err)
			cmd := &cobra.Command{Use: "check"}
			cmd.SetOut(stdout)
			cmd.SetErr(stderr)
			cmd.SetContext(context.WithValue(t.Context(), displayEnvironmentKey{}, displayEnvironment{
				environ: []string{"PAGER=exit 99", transport.noColor}, screen: display.TerminalScreen,
			}))
			options := checkrun.Options{}
			setHumanCheckOutput(cmd, &options)
			wait := checkslots.Waiting{Info: checkslots.Info{TaskID: "FID-111111", Check: "test", Worktree: "/a long waiting worktree with \x1b[2J controls"}, Holders: []checkslots.Info{
				{TaskID: "FID-222222", Check: "lint", Worktree: "/a holder with since in its path and a long name", Since: "2026-12-18T04:03:01Z"},
				{TaskID: "FID-333333", Check: "build", Worktree: "/second holder", Since: "2026-12-18T04:04:01Z"},
			}}
			message := checkslots.Describe(wait)
			warning := "CHK-123456 never finished; its process has stopped"
			if err := options.Waiting(message); err != nil {
				t.Fatal(err)
			}
			if err := options.Warning("⚠ " + warning); err != nil {
				t.Fatal(err)
			}
			ansi := regexp.MustCompile("\033\\[[0-9;]*m")
			out, diagnostics := readOut(), readErr()
			for i, stream := range []struct {
				text, want string
				screen     *display.Screen
			}{{out, "⚠ " + warning, transport.out}, {diagnostics, "⚠ " + cli.EscapeControlText(message), transport.err}} {
				plain := ansi.ReplaceAllString(stream.text, "")
				if strings.Join(strings.Fields(plain), " ") != stream.want || strings.ContainsRune(stream.text, '\x1b') != (stream.screen != nil && transport.noColor == "") {
					t.Fatalf("stream %d = %q, want %q with destination colour", i, stream.text, stream.want)
				}
				// Existing consumers require every wait's evidence on one line.
				if i == 1 {
					if plain != stream.want+"\n" {
						t.Fatalf("wait must retain its single-line contract: %q", plain)
					}
					continue
				}
				for _, line := range strings.Split(strings.TrimSuffix(plain, "\n"), "\n") {
					if display.VisibleWidth(line) > humanBoxWidth(stream.screen) {
						t.Fatalf("stream %d ignored its width: %q", i, line)
					}
				}
			}
			for _, path := range []string{wait.Worktree, wait.Holders[0].Worktree, wait.Holders[1].Worktree} {
				if !strings.Contains(ansi.ReplaceAllString(diagnostics, ""), cli.EscapeControlText(path)) {
					t.Fatalf("split or lost a worktree path: %q", diagnostics)
				}
			}
			if (options.Output != nil) != (transport.out != nil) {
				t.Fatal("child streaming does not follow stdout's terminal")
			}
		})
	}
}

func TestDoneHouseStyleReconciliationTerminal(t *testing.T) {
	t.Parallel()
	for _, noColor := range []string{"", "NO_COLOR=1", "NO_COLOR="} {
		for _, screen := range []*display.Screen{nil, {Width: 53, Height: 1}, {Width: 160, Height: 1}} {
			stdout, readOut := humanTestDestination(t, screen)
			cmd := &cobra.Command{Use: "done"}
			cmd.SetOut(stdout)
			cmd.SetContext(context.WithValue(t.Context(), displayEnvironmentKey{}, displayEnvironment{
				environ: []string{"PAGER=exit 99", noColor}, screen: display.TerminalScreen,
			}))
			id := "FID-" + strings.Repeat("a", 90)
			message := strings.Repeat("Keep every part of this evidence ", 5) + "\x1b[2J\nend"
			action := "fid check --hold HLD-123456 --actor agent:builder --idempotency-key " + strings.Repeat("long-key", 12)
			outcomes := []donework.TaskOutcome{
				{TaskID: "FID-111111", Status: "completed"},
				{TaskID: "FID-222222", Status: "waiting", Refusal: &donework.Refusal{Message: "merged, waiting for CI", Next: "wait for CI to finish, then retry fid done", Details: map[string]any{"gate": "ci"}}},
				{TaskID: "FID-333333", Status: "github-unavailable", Refusal: &donework.Refusal{Message: "GitHub confirmation unavailable"}},
				{TaskID: id, Status: "refused", Refusal: &donework.Refusal{Message: message, Next: action, Details: map[string]any{"gate": "primary-review"}}},
			}
			if err := writeDoneOutcomes(cmd, outcomes); err != nil {
				t.Fatal(err)
			}
			out := readOut()
			plain := regexp.MustCompile("\033\\[[0-9;]*m").ReplaceAllString(out, "")
			if strings.ContainsRune(out, '\x1b') != (screen != nil && noColor != "NO_COLOR=1") || strings.Count(plain, "  → ") != 2 || !strings.Contains(plain, id) {
				t.Fatalf("reconciliation colour, next steps or ID: %q", out)
			}
			flat := strings.Join(strings.Fields(strings.ReplaceAll(plain, " \\\n    ", " ")), " ")
			want := "✓ Completed FID-111111 · merged with CI green ⚠ Waiting FID-222222 · merged, waiting for CI (ci) → wait for CI to finish, then retry fid done ⚠ GitHub unavailable FID-333333 · GitHub confirmation unavailable ✗ Refused " + id + " · " + cli.EscapeControlText(message) + " (primary-review) → " + action
			if flat != want {
				t.Fatalf("reconciliation lost evidence: %q, want %q", flat, want)
			}
			if screen != nil && noColor != "NO_COLOR=1" {
				for _, role := range []string{"\033[32m✓", "\033[33m⚠", "\033[31m✗", "\033[36m" + id + "\033[0m"} {
					if !strings.Contains(out, role) {
						t.Fatalf("missing reconciliation role %q in %q", role, out)
					}
				}
			}
			for _, line := range strings.Split(strings.TrimSuffix(plain, "\n"), "\n") {
				if display.VisibleWidth(line) > humanBoxWidth(screen) && !strings.Contains(line, id) && !strings.Contains(line, strings.Repeat("long-key", 12)) {
					t.Fatalf("reconciliation ignored width: %q", line)
				}
			}
		}
	}
}
