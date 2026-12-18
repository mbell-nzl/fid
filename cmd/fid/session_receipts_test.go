package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/spf13/cobra"
)

var sessionReceiptCases = []struct{ name, want string }{
	{"start", "✓ Started FID-9f13aa · Standard"},
	{"already-started", "✓ FID-9f13aa is already started · Standard"},
	{"heartbeat", "✓ Held FID-9f13aa until 23:00"},
	{"park-started", "✓ Parked FID-9f13aa · kept for this worktree"},
	{"park-unstarted", "✓ Parked FID-9f13aa · back in the queue"},
	{"park-waiting", "✓ Parked FID-9f13aa · waiting for a person's answer"},
	{"takeover", "✓ Took over FID-9f13aa · it's yours in this worktree"},
	{"handoff-empty", "✓ Handed FID-9f13aa to review · no checks required · PR #63"},
	{"handoff-one", "✓ Handed FID-9f13aa to review · 1 check passed · PR #63"},
	{"handoff-many", "✓ Handed FID-9f13aa to review · 2 checks passed · PR #63"},
	{"usage", "✓ Recorded 15752 tokens for FID-9f13aa (build)"},
	{"usage-zero", "✓ Recorded 0 tokens for FID-9f13aa (build)"},
	{"usage-large", "✓ Recorded 9007199254740993 tokens for FID-9f13aa (build)"},
}

func sessionReceiptFixture(t *testing.T, name string) (*statusFixture, []string) {
	t.Helper()
	if strings.HasPrefix(name, "handoff-") {
		names := map[string]string{"handoff-empty": "[]", "handoff-one": "['always']", "handoff-many": "['always', 'empty']"}[name]
		f := requiredCheckFixture(t, names)
		requiredNames(t, checkRequired(t, f, "checks"))
		return f, handoffArgs("receipt")
	}
	state := "in_progress"
	if name == "start" || name == "park-unstarted" {
		state = "todo"
	}
	f := clonedPlannedStartFixture(t, state, stringPointer("standard"))
	args := []string{"--hold", "HLD-aaaaaa", "--actor", "agent:claude-builder"}
	switch name {
	case "start", "already-started":
		args = append([]string{"start"}, args...)
	case "heartbeat":
		return f, append([]string{"heartbeat"}, args...)
	case "park-started", "park-unstarted":
		args = append(append([]string{"park"}, args...), "--interrupted", "--reason", "Session interrupted")
	case "park-waiting":
		args = append(append([]string{"park"}, args...), "--waiting", "Which rule applies?")
	case "takeover":
		args = []string{"takeover", "FID-9f13aa", "--actor", "human:mark", "--reason", "Continue here"}
	case "usage", "usage-zero", "usage-large":
		path := filepath.Join(t.TempDir(), "agent output.jsonl")
		raw, err := os.ReadFile("../../internal/usagerecord/testdata/codex.jsonl")
		if err != nil {
			t.Fatal(err)
		}
		if name != "usage" {
			count := map[string]string{"usage-zero": "0", "usage-large": "9007199254740993"}[name]
			raw = []byte(fmt.Sprintf(`{"type":"turn.completed","usage":{"input_tokens":%s,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":0,"reasoning_output_tokens":0}}`, count))
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(append([]string{"usage", "record"}, args...), "--tool", "codex", "--tool-output", path)
	default:
		t.Fatalf("unknown receipt case %q", name)
	}
	args = append(args, "--idempotency-key", "receipt")
	if name == "already-started" {
		// Materialise the trusted policy snapshot before measuring the no-op.
		lifecycleResult(t, f.run(append([]string{"--json"}, args...)...), "task.start")
	}
	return f, args
}

func TestSessionReceiptSuccess(t *testing.T) {
	t.Parallel()
	for _, test := range sessionReceiptCases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f, args := sessionReceiptFixture(t, test.name)
			before := startEventCount(t, f.workspace)
			got := f.run(args...)
			if got.err != nil || got.stderr != "" || got.stdout != test.want+"\n" {
				t.Fatalf("receipt = %#v, want %q", got, test.want+"\n")
			}
			after := startEventCount(t, f.workspace)
			if test.name == "already-started" && after != before {
				t.Fatal("already-started receipt wrote an event")
			}
			if again := f.run(args...); again != got || test.name != "heartbeat" && startEventCount(t, f.workspace) != after {
				t.Fatalf("repeated receipt = %#v, want %#v without another event except heartbeat", again, got)
			}
		})
	}
}

func TestSessionReceiptLongValues(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		screen *display.Screen
		width  int
	}{
		{"pipe", nil, 72}, {"floor", &display.Screen{Width: 20, Height: 1}, 53}, {"wide", &display.Screen{Width: 160, Height: 1}, 160},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f, args := sessionReceiptFixture(t, "handoff-one")
			number := strings.Repeat("1234567890", 9)
			args[6] = "https://github.com/mbell-nzl/fid/pull/" + number
			f.screen, f.environ = test.screen, []string{"NO_COLOR=1", "PAGER=exit 99"}
			got := f.run(args...)
			want := "✓ Handed FID-9f13aa to review · 1 check passed · PR #" + number
			if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(got.stdout), " ") != want || !strings.Contains(got.stdout, "#"+number) {
				t.Fatalf("long receipt = %#v, want full %q", got, want)
			}
			for index, line := range strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n") {
				if display.VisibleWidth(line) > test.width && strings.TrimSpace(line) != "#"+number || index > 0 && !strings.HasPrefix(line, "  ") {
					t.Fatalf("receipt width or indentation: %q (width %d)", line, test.width)
				}
			}
		})
	}
}

func TestSessionReceiptLongIDs(t *testing.T) {
	t.Parallel()
	for _, test := range sessionReceiptCases {
		if test.name == "handoff-one" || test.name == "handoff-many" {
			continue // Their check results already belong to the fixture's task.
		}
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f, args := sessionReceiptFixture(t, test.name)
			id := "FID-" + strings.Repeat("a", 80)
			state := "in_progress"
			if test.name == "start" || test.name == "park-unstarted" {
				state = "todo"
			}
			f.seed([]readyCommandRow{statusTask(id, "Long identifier", state, nil, nil, nil)}, nil)
			startSQL(t, f, "UPDATE issues SET lane='standard' WHERE id='"+id+"'")
			startSQL(t, f, "UPDATE holds SET task_id='"+id+"' WHERE id='HLD-aaaaaa'")
			if test.name == "takeover" {
				args[1] = id
			}
			f.screen, f.environ = &display.Screen{Width: 53, Height: 1}, []string{"NO_COLOR=1", "PAGER=exit 99"}
			got := f.run(args...)
			want := strings.ReplaceAll(test.want, "FID-9f13aa", id)
			if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(got.stdout), " ") != want || !strings.Contains(got.stdout, id) {
				t.Fatalf("long ID receipt = %#v, want full %q", got, want)
			}
			for index, line := range strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n") {
				if display.VisibleWidth(line) > 53 && strings.TrimSpace(line) != id || index > 0 && !strings.HasPrefix(line, "  ") {
					t.Fatalf("receipt width or indentation: %q", line)
				}
			}
		})
	}
}

func TestSessionReceiptEscapesIDs(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ verb, suffix string }{
		{"Started", " · Standard"}, {"", " is already started · Standard"},
		{"Held", " until 23:00"}, {"Parked", " · waiting for a person's answer"},
		{"Recorded 9007199254740993 tokens for", " (build)"},
	} {
		t.Run(test.verb, func(t *testing.T) {
			t.Parallel()
			// Exercise the presentation boundary directly: journal admission
			// rejects control-bearing IDs on usage and waiting writes.
			var stdout, stderr bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetContext(context.WithValue(context.Background(), displayEnvironmentKey{}, displayEnvironment{
				screen: func(io.Writer) *display.Screen { return &display.Screen{Width: 53, Height: 1} },
			}))
			id := "FID-\x1b[2J\n" + strings.Repeat("a", 60)
			err := writeSessionReceipt(cmd, test.verb, id, test.suffix)
			want := "✓ "
			if test.verb != "" {
				want += test.verb + " "
			}
			want += cli.EscapeControlText(id) + test.suffix
			got := stdout.String()
			if err != nil || stderr.Len() != 0 || strings.Join(strings.Fields(got), " ") != want || !strings.Contains(got, cli.EscapeControlText(id)) || strings.ContainsRune(got, '\x1b') {
				t.Fatalf("escaped receipt = %q, stderr %q, error %v; want full %q", got, stderr.String(), err, want)
			}
		})
	}
}

func TestSessionReceiptRefusals(t *testing.T) {
	t.Parallel()
	for _, command := range [][]string{{"start"}, {"heartbeat"}, {"park", "--interrupted", "--reason", "Stop"}, {"takeover", "FID-9f13aa", "--reason", "Continue"}, {"handoff", "--pr", "https://github.com/mbell-nzl/fid/pull/63"}, {"usage", "record", "--tool", "codex", "--tool-output", "/missing/input"}} {
		t.Run(strings.Join(command[:1], " "), func(t *testing.T) {
			t.Parallel()
			f := clonedPlannedStartFixture(t, "in_progress", stringPointer("standard"))
			args := append(append([]string{}, command...), "--actor", "agent:other")
			if command[0] != "heartbeat" {
				args = append(args, "--idempotency-key", "refusal")
			}
			if command[0] != "takeover" {
				args = append(args, "--hold", "HLD-aaaaaa")
			}
			before := startEventCount(t, f.workspace)
			human, json := f.run(args...), f.run(append([]string{"--json"}, args...)...)
			if human.err == nil || json.err == nil || human.stdout != "" || json.stdout != "" || cli.ExitCode(human.err) != cli.ExitCode(json.err) ||
				!strings.HasPrefix(human.stderr, "✗ error: ") || !strings.Contains(human.stderr, "\n  reason: ") || startEventCount(t, f.workspace) != before {
				t.Fatalf("refusal = %#v, JSON %#v; want stderr-only refusals without another event", human, json)
			}
		})
	}
}

func TestSessionReceiptRefusalKeepsWorktreePath(t *testing.T) {
	t.Parallel()
	// Stay within the existing 200-scalar reason budget while exceeding width.
	f := cloneStatusFixtureAt(t, 100*time.Hour, "", "work tree")
	nextWork(f)
	f.hold("HLD-bbbbbb", "FID-c2d4e5", "", time.Minute)
	f.screen, f.environ = &display.Screen{Width: 53, Height: 1}, []string{"NO_COLOR=1"}
	args := []string{"takeover", "FID-71a0c2", "--actor", "human:mark", "--reason", "Continue"}
	before := startEventCount(t, f.workspace)
	got := f.run(args...)
	if cli.ExitCode(got.err) != 4 || got.stdout != "" || !strings.Contains(got.stderr, f.workspace) || startEventCount(t, f.workspace) != before {
		t.Fatalf("path refusal = %#v, want stderr-only refusal with whole %q and no event", got, f.workspace)
	}
	json := f.run(append([]string{"--json"}, args...)...)
	assertJSONFailureCode(t, json.stderr, "task.takeover", "worktree-busy")
}
