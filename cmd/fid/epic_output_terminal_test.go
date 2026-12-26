//go:build linux

package main

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/spf13/cobra"
)

func runEpicHuman(t *testing.T, f *statusFixture, args []string, answer string, stdout, stderr *display.Screen, noColor string) commandExecutionResult {
	t.Helper()
	out, readOut := humanTestDestination(t, stdout)
	errout, readErr := humanTestDestination(t, stderr)
	cmd := newRootCommandAt(f.workspace)
	old, _, _ := cmd.Find([]string{"epic"})
	cmd.RemoveCommand(old)
	cmd.AddCommand(newEpicCommandWithTerminal(func(any) bool { return true }))
	cmd.SetOut(out)
	cmd.SetErr(errout)
	cmd.SetIn(strings.NewReader(answer))
	cmd.SetArgs(args)
	cmd.SetContext(context.WithValue(cmd.Context(), displayEnvironmentKey{}, displayEnvironment{
		environ: []string{"PAGER=exit 99", "XDG_CONFIG_HOME=" + f.configHome, noColor},
		now:     time.Now, screen: display.TerminalScreen,
	}))
	err := cmd.Execute()
	return commandExecutionResult{stdout: readOut(), stderr: readErr(), err: err}
}

func TestEpicHumanApprovalTransports(t *testing.T) {
	t.Parallel()
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, transport := range []struct {
		name                 string
		out, err             *display.Screen
		noColor              string
		outColour, errColour bool
	}{
		{"pipes", nil, nil, "", false, false},
		{"stderr terminal", nil, &display.Screen{Width: 53, Height: 1}, "", false, true},
		{"stdout terminal", &display.Screen{Width: 100, Height: 1}, nil, "", true, false},
		{"NO_COLOR", &display.Screen{Width: 80, Height: 1}, &display.Screen{Width: 53, Height: 1}, "NO_COLOR=1", false, false},
		{"empty NO_COLOR", &display.Screen{Width: 80, Height: 1}, &display.Screen{Width: 100, Height: 1}, "NO_COLOR=", true, true},
	} {
		t.Run(transport.name, func(t *testing.T) {
			t.Parallel()
			f, epic := newEpicCancellationFixture(t)
			args := []string{"epic", "approve", epic, "--actor", "human:mark", "--reason", "Approved", "--idempotency-key", "approve"}
			got := runEpicHuman(t, f, args, epic+"\n", transport.out, transport.err, transport.noColor)
			if got.err != nil || ansi.ReplaceAllString(got.stdout, "") != "✓ Approved epic "+epic+"\n" || strings.ContainsRune(got.stdout, '\x1b') != transport.outColour || strings.ContainsRune(got.stderr, '\x1b') != transport.errColour {
				t.Fatalf("approval = %#v", got)
			}
			width := 72
			if transport.err != nil {
				width = transport.err.Width
			}
			assertEpicPreview(t, ansi.ReplaceAllString(got.stderr, ""), epicOutputPlanForID(epic), width)
			before := startEventCount(t, f.workspace)
			if again := runEpicHuman(t, f, args, "", transport.out, transport.err, transport.noColor); again.err != nil || again.stdout != got.stdout || again.stderr != "" || startEventCount(t, f.workspace) != before {
				t.Fatalf("approval retry = %#v", again)
			}
		})
	}
}

func epicOutputPlanForID(id string) (p epicplan.Plan) {
	p.EpicID = id
	return p
}

func TestEpicHumanPreviewTerminal(t *testing.T) {
	t.Parallel()
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, noColor := range []string{"", "NO_COLOR=1"} {
		t.Run(noColor, func(t *testing.T) {
			t.Parallel()
			out, readOut := humanTestDestination(t, &display.Screen{Width: 53, Height: 1})
			cmd := &cobra.Command{}
			cmd.SetErr(out)
			cmd.SetContext(context.WithValue(context.Background(), displayEnvironmentKey{}, displayEnvironment{
				environ: []string{noColor, "PAGER=exit 99"}, screen: display.TerminalScreen,
			}))
			p := epicOutputPlan(false)
			if err := writeEpicPreview(cmd, p); err != nil {
				t.Fatal(err)
			}
			got := readOut()
			assertEpicPreview(t, ansi.ReplaceAllString(got, ""), p, 53)
			if strings.ContainsRune(got, '\x1b') != (noColor == "") {
				t.Fatalf("preview colour = %q", got)
			}
			if noColor == "" {
				for _, token := range []string{
					"\033[1mfid epic approve\033[0m", "\033[36mFID-111111\033[0m", "\033[36mV1\033[0m",
					"\033[33m[ASSURED]\033[0m", "\033[2m[no lane]\033[0m", "\033[2mwill accept\033[0m",
					"\033[32m✓\033[0m", "\033[2m✗\033[0m",
				} {
					if !strings.Contains(got, token) {
						t.Errorf("missing role %q: %q", token, got)
					}
				}
			}
		})
	}
}

func TestEpicHumanPreviewUsesRecordedLane(t *testing.T) {
	t.Parallel()
	f := approvalDisplayFixture(t)
	const task, epic = "FID-9f13aa", "FID-e3a1c0"
	waiveSuccess(t, waiveForTest(f, task, task+"\n", true, "--lane", "standard"))
	show := f.run("show", epic)
	if show.err != nil || !strings.Contains(show.stdout, "  ● "+task+"  [standard]  Harden login rate limiting       in review\n") {
		t.Fatalf("show must display the effective lane: %#v", show)
	}
	before := snapshotWorkspacePersistence(t, f.workspace)
	got := runEpicHuman(t, f, []string{"epic", "approve", epic, "--actor", "human:mark", "--reason", "Check recorded lane"}, "\n", nil, nil, "")
	if got.err != nil || got.stdout != "" || !strings.Contains(got.stderr, "  ● "+task+"  [ASSURED]   Harden login rate limiting       in review\n") {
		t.Fatalf("preview must display the recorded lane: %#v", got)
	}
	if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
		t.Fatal("cancelling the preview changed the ledger")
	}
}

func TestEpicHumanCancelledApproval(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{"wrong\n", ""} {
		t.Run(answer, func(t *testing.T) {
			t.Parallel()
			f, epic := newEpicCancellationFixture(t)
			before := snapshotWorkspacePersistence(t, f.workspace)
			got := runEpicHuman(t, f, []string{"epic", "approve", epic, "--actor", "human:mark", "--reason", "Approve"}, answer, nil, nil, "")
			if got.err != nil || got.stdout != "" || !strings.HasSuffix(got.stderr, "○ Epic approval cancelled; nothing recorded\n") || !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
				t.Fatalf("cancelled approval = %#v", got)
			}
		})
	}
}

func TestEpicHumanRefusalAdvice(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	for _, action := range []string{"approve", "add", "update", "remove", "pass", "verify"} {
		t.Run(action, func(t *testing.T) {
			args := []string{"epic", "validation", action, "FID-missing", "--actor", "human:mark", "--idempotency-key", "missing"}
			switch action {
			case "approve":
				args = []string{"epic", "approve", "FID-missing", "--actor", "human:mark", "--reason", "Approve"}
			case "pass", "update", "remove":
				args = append(args[:4], append([]string{"V1"}, args[4:]...)...)
			}
			if action == "pass" {
				args = append(args, "--reason", "Verified")
			}
			if action == "add" || action == "update" {
				args = append(args, "--claim", "Claim", "--verifier", "review:code")
			}
			before := snapshotWorkspacePersistence(t, f.workspace)
			for _, noColor := range []string{"", "NO_COLOR=1"} {
				got := runEpicHuman(t, f, args, "", nil, &display.Screen{Width: 53, Height: 1}, noColor)
				flat := strings.Join(strings.Fields(regexp.MustCompile("\033\\[[0-9;]*m").ReplaceAllString(got.stderr, "")), " ")
				if cli.ExitCode(got.err) != 2 || got.stdout != "" || !strings.Contains(flat, "allowed=an open epic") || strings.Contains(flat, "hand-off") || strings.ContainsRune(got.stderr, '\x1b') != (noColor == "") {
					t.Fatalf("refusal = %#v", got)
				}
			}
			if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
				t.Fatal("refusal changed ledger")
			}
			// JSON retains the existing canonical details, including its wording.
			jsonArgs := append([]string{"--json"}, args...)
			got := runEpicHuman(t, f, jsonArgs, "", nil, nil, "")
			if cli.ExitCode(got.err) != 2 || got.stdout != "" || !strings.Contains(got.stderr, `"allowed":["an independent review of the latest hand-off"]`) {
				t.Fatalf("JSON refusal changed: %#v", got)
			}
		})
	}
	got := f.run("epic", "validation", "pass", epic, "V1", "--actor", "agent:builder", "--reason", "Reviewed")
	if cli.ExitCode(got.err) != 5 || got.stdout != "" || !strings.Contains(got.stderr, "authority-denied") {
		t.Fatalf("person boundary = %#v", got)
	}
}

func TestEpicHumanValidationTransports(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	claim := strings.Repeat("Retain the recorded claim ", 5) + "sentinel\n\x1b[2J"
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, action := range []string{"add", "update", "pass", "remove"} {
		args := []string{"epic", "validation", action, epic}
		if action != "add" {
			args = append(args, "V1")
		}
		args = append(args, "--actor", "human:mark", "--idempotency-key", action)
		if action == "add" || action == "update" {
			args = append(args, "--claim", claim, "--verifier", "review:code")
		}
		if action == "pass" {
			args = append(args, "--reason", "Reviewed")
		}
		fields, _ := lifecycleResult(t, f.runWithEpicTerminals(append([]string{"--json"}, args...)...), "epic.validation."+action)
		if action == "pass" && fields["validation"] != nil {
			t.Fatal("human receipt data leaked into the JSON pass result")
		}
		before := startEventCount(t, f.workspace)
		for _, transport := range []struct {
			screen  *display.Screen
			noColor string
			colour  bool
		}{
			{nil, "", false},
			{&display.Screen{Width: 53, Height: 1}, "", true},
			{&display.Screen{Width: 53, Height: 1}, "NO_COLOR=1", false},
		} {
			got := runEpicHuman(t, f, args, "", transport.screen, &display.Screen{Width: 100, Height: 1}, transport.noColor)
			plain := ansi.ReplaceAllString(got.stdout, "")
			verb := map[string]string{"add": "Added", "update": "Updated", "remove": "Removed", "pass": "Passed"}[action]
			want := "✓ " + verb + " validation " + epic + " · V1 · " + cli.EscapeControlText(claim)
			if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(plain), " ") != want || strings.ContainsRune(got.stdout, '\x1b') != transport.colour {
				t.Fatalf("%s receipt = %#v; want %q", action, got, want)
			}
			width := 72
			if transport.screen != nil {
				width = transport.screen.Width
			}
			assertEpicOutputWidth(t, plain, width)
			if transport.colour {
				for _, token := range []string{"\033[32m✓ ", "\033[36m" + epic + "\033[0m", "\033[36mV1\033[0m"} {
					if !strings.Contains(got.stdout, token) {
						t.Errorf("missing role %q: %q", token, got.stdout)
					}
				}
			}
		}
		if startEventCount(t, f.workspace) != before {
			t.Fatalf("%s retries wrote events", action)
		}
	}
}

func TestEpicHumanVerifyTransports(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	appendPolicy(t, f.workspace, "\n[checks.good]\nrun=['true']\ntimeout='5s'\n[checks.bad]\nrun=['false']\ntimeout='5s'\n")
	commit := policyCommit(t, f.workspace)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", commit)
	claim := strings.Repeat("Keep the full verification claim ", 4) + "sentinel\n\x1b[2J"
	for _, name := range []string{"good", "bad"} {
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", claim, "--verifier", "check:"+name, "--actor", "agent:builder", "--idempotency-key", name), "epic.validation.add")
	}
	args := []string{"epic", "validation", "verify", epic, "--actor", "agent:builder", "--idempotency-key", "verify"}
	lifecycleResult(t, f.run(append([]string{"--json"}, args...)...), "epic.validation.verify")
	ansi := regexp.MustCompile("\033\\[[0-9;]*m")
	for _, noColor := range []string{"", "NO_COLOR=1"} {
		got := runEpicHuman(t, f, args, "", &display.Screen{Width: 53, Height: 1}, nil, noColor)
		plain := ansi.ReplaceAllString(got.stdout, "")
		want := fmt.Sprintf("✓ Recorded verification %s ✓ V1 passed · %s · %s ✗ V2 failed · %s · %s", epic, commit, cli.EscapeControlText(claim), commit, cli.EscapeControlText(claim))
		if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(plain), " ") != want || strings.ContainsRune(got.stdout, '\x1b') != (noColor == "") {
			t.Fatalf("verify receipt = %#v; want %q", got, want)
		}
		assertEpicOutputWidth(t, plain, 53)
		if noColor == "" {
			for _, token := range []string{"\033[32m✓ ", "\033[31m✗ ", "\033[36mV1\033[0m", "\033[36mV2\033[0m", "\033[36m" + commit + "\033[0m"} {
				if !strings.Contains(got.stdout, token) {
					t.Errorf("missing role %q: %q", token, got.stdout)
				}
			}
		}
	}
}

func TestEpicHumanWarningTransports(t *testing.T) {
	t.Parallel()
	for _, noColor := range []string{"", "NO_COLOR=1"} {
		t.Run(noColor, func(t *testing.T) {
			t.Parallel()
			out, readOut := humanTestDestination(t, &display.Screen{Width: 53, Height: 1})
			cmd := &cobra.Command{}
			cmd.PersistentFlags().Bool("json", false, "")
			cmd.SetOut(out)
			cmd.SetContext(context.WithValue(context.Background(), displayEnvironmentKey{}, displayEnvironment{
				environ: []string{noColor}, screen: display.TerminalScreen,
			}))
			warning := "More than 10 validations; consider splitting the epic"
			result := epicwork.Result{EpicID: "FID-123456", Validation: &epicplan.Validation{ID: "V11", Claim: "Claim"}, Warnings: []string{warning}}
			if err := writeEpicResult(cmd, "epic.validation.add", result, ""); err != nil {
				t.Fatal(err)
			}
			got := readOut()
			plain := regexp.MustCompile("\033\\[[0-9;]*m").ReplaceAllString(got, "")
			if !strings.Contains(strings.Join(strings.Fields(plain), " "), "⚠ "+warning) || strings.Contains(got, "\033[33m⚠ ") != (noColor == "") {
				t.Fatalf("warning = %q", got)
			}
			assertEpicOutputWidth(t, plain, 53)
		})
	}
}
