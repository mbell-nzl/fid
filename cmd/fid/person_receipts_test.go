package main

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
)

var personDecisionID = regexp.MustCompile(`PDN-[0-9a-f]{6}`)

func personReceiptFixture(t *testing.T, name string, long bool) (*statusFixture, []string, string) {
	t.Helper()
	f := cloneLifecycleFixture(t)
	nextWork(f)
	task, reason := "FID-9f13aa", "Cover both edge cases"
	if long {
		reason = strings.Repeat("Keep every word of this guidance ", 6) + "\x1b[2J\nend"
	}
	var args []string
	var want string
	switch name {
	case "accept":
		startSQL(t, f, `INSERT INTO issue_creators VALUES('FID-9f13aa','agent:orchestrator')`)
		args = []string{"accept", task, "--actor", "human:mark"}
		want = "✓ Accepted " + task + " · decision PDN-<new>"
	case "answer":
		name := "work tree"
		if long {
			name = strings.Repeat("long work tree ", 8) + "\x1b[2J\nend"
		}
		f = cloneStatusFixtureAt(t, 100*time.Hour, "", name)
		nextWork(f)
		f.hold("HLD-aaaaaa", task, "", time.Minute)
		parkWaiting(t, f, "HLD-aaaaaa", waitingQuestion, "waiting")
		args = []string{"answer", task, "Exclude authentication failures.", "--actor", "human:mark", "--idempotency-key", "answer"}
		want = "✓ Answered " + task + " · it resumes in " + cli.EscapeControlText(f.workspace)
	case "hold":
		f, task = canonicalReviewFixture(t)
		args = []string{"hold", task, "--actor", "human:mark", "--reason", reason, "--idempotency-key", "hold"}
		want = "✓ Held " + task + " · " + cli.EscapeControlText(reason)
	case "rework":
		args = []string{"rework", "allow", task, "--actor", "human:mark", "--rounds", "2", "--reason", reason}
		want = "✓ Allowed 2 more rework rounds for " + task + " · " + cli.EscapeControlText(reason)
	default:
		t.Fatalf("unknown person receipt %q", name)
	}
	return f, args, want
}

func TestPersonReceiptSuccessAndRetries(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"accept", "answer", "hold", "rework"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, args, want := personReceiptFixture(t, name, false)
			got := f.run(args...)
			want += "\n"
			if name == "answer" {
				want = strings.Replace(want, " in ", " in\n  ", 1)
			}
			if got.err != nil || got.stderr != "" || personDecisionID.ReplaceAllString(got.stdout, "PDN-<new>") != want {
				t.Fatalf("receipt = %#v, want %q", got, want)
			}
			before := startEventCount(t, f.workspace)
			if again := f.run(args...); again != got {
				t.Fatalf("repeated receipt = %#v, want %#v", again, got)
			}
			if after := startEventCount(t, f.workspace); name != "rework" && after != before || name == "rework" && after != before+1 {
				t.Fatalf("repeated %s changed event count from %d to %d", name, before, after)
			}
		})
	}
}

func TestPersonReceiptLongValues(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"answer", "hold", "rework"} {
		for _, size := range []struct {
			name   string
			screen *display.Screen
			width  int
		}{{"pipe", nil, 72}, {"floor", &display.Screen{Width: 20, Height: 1}, 53}, {"wide", &display.Screen{Width: 160, Height: 1}, 160}} {
			t.Run(name+"/"+size.name, func(t *testing.T) {
				t.Parallel()
				f, args, want := personReceiptFixture(t, name, true)
				f.screen, f.environ = size.screen, []string{"NO_COLOR=1", "PAGER=exit 99"}
				got := f.run(args...)
				if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(got.stdout), " ") != want || strings.ContainsRune(got.stdout, '\x1b') {
					t.Fatalf("long receipt = %#v, want full %q", got, want)
				}
				path := strings.TrimPrefix(want, "✓ Answered FID-9f13aa · it resumes in ")
				if name == "answer" && !strings.Contains(got.stdout, path) {
					t.Fatalf("split structured path: %q", got.stdout)
				}
				for index, line := range strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n") {
					if display.VisibleWidth(line) > size.width && (name != "answer" || strings.TrimSpace(line) != path) || index > 0 && !strings.HasPrefix(line, "  ") {
						t.Fatalf("receipt width or indentation: %q (width %d)", line, size.width)
					}
				}
			})
		}
	}
}

func TestPersonReceiptAcceptSeveralAndNoOp(t *testing.T) {
	t.Parallel()
	f, args, _ := personReceiptFixture(t, "accept", false)
	args = append(args[:2:2], append([]string{"FID-71a0c2"}, args[2:]...)...)
	got := f.run(args...)
	want := "✓ Accepted FID-9f13aa · decision PDN-<new>\n✓ Accepted FID-71a0c2 · decision PDN-<new>\n"
	if got.err != nil || got.stderr != "" || personDecisionID.ReplaceAllString(got.stdout, "PDN-<new>") != want {
		t.Fatalf("multiple receipts = %#v, want %q", got, want)
	}
	before := startEventCount(t, f.workspace)
	if again := f.run(args...); again != got || startEventCount(t, f.workspace) != before {
		t.Fatalf("accepted no-op = %#v, want unchanged %#v without an event", again, got)
	}
}

func TestPersonReceiptLongID(t *testing.T) {
	t.Parallel()
	f := cloneLifecycleFixture(t)
	id := "FID-" + strings.Repeat("a", 90)
	f.seed([]readyCommandRow{statusTask(id, "Long identifier", "todo", nil, nil, nil)}, nil)
	f.screen, f.environ = &display.Screen{Width: 53, Height: 1}, []string{"NO_COLOR=1", "PAGER=exit 99"}
	got := f.run("accept", id, "--actor", "human:mark")
	want := "✓ Accepted\n  " + id + "\n  · decision PDN-<new>\n"
	if got.err != nil || got.stderr != "" || personDecisionID.ReplaceAllString(got.stdout, "PDN-<new>") != want {
		t.Fatalf("long ID receipt = %#v, want full %q", got, want)
	}
}

func TestPersonReceiptRefusals(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"accept", "answer", "hold", "rework"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, args, _ := personReceiptFixture(t, name, false)
			for i, arg := range args {
				if arg == "human:mark" {
					args[i] = "agent:builder"
				}
			}
			before := startEventCount(t, f.workspace)
			human, json := f.run(args...), f.run(append([]string{"--json"}, args...)...)
			operation := "task." + name
			if name == "rework" {
				operation = "task.rework-allow"
			}
			assertJSONFailureCode(t, json.stderr, operation, "authority-denied")
			if cli.ExitCode(human.err) != 5 || cli.ExitCode(json.err) != 5 || human.stdout != "" || json.stdout != "" ||
				!strings.HasPrefix(human.stderr, "✗ error: ") || !strings.Contains(human.stderr, "\n  reason: authority-denied;") || startEventCount(t, f.workspace) != before {
				t.Fatalf("refusals = %#v, %#v; want stderr-only authority failures without an event", human, json)
			}
		})
	}
}

func TestPersonReceiptLargeRoundCount(t *testing.T) {
	t.Parallel()
	f, args, _ := personReceiptFixture(t, "rework", false)
	for i, arg := range args {
		if arg == "2" {
			args[i] = "9223372036854775807"
		}
	}
	got := f.run(args...)
	want := "✓ Allowed 9223372036854775807 more rework rounds for FID-9f13aa · Cover both edge cases"
	if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(got.stdout), " ") != want {
		t.Fatalf("large round receipt = %#v, want %q", got, want)
	}
}
