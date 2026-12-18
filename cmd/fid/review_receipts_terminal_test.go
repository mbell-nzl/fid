//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
)

func TestReviewAndFindingReceiptTransports(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"record", "changes", "answer", "close", "defer"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, transport := range []struct {
				name    string
				screen  *display.Screen
				noColor string
				colour  bool
			}{
				{"pipe", nil, "", false},
				{"terminal", &display.Screen{Width: 53, Height: 1}, "", true},
				{"NO_COLOR", &display.Screen{Width: 53, Height: 1}, "NO_COLOR=1", false},
				{"empty NO_COLOR", &display.Screen{Width: 100, Height: 1}, "NO_COLOR=", true},
			} {
				t.Run(transport.name, func(t *testing.T) {
					t.Parallel()
					f, args, want, ids := reviewReceiptFixture(t, name)
					got := runPersonReceiptTerminal(t, f, args, transport.screen, transport.noColor)
					plain := regexp.MustCompile("\033\\[[0-9;]*m").ReplaceAllString(got.stdout, "")
					if name == "defer" {
						created := regexp.MustCompile(`FID-[0-9a-f]{6}`).FindString(plain)
						if created == "" {
							t.Fatalf("missing discovered task: %#v", got)
						}
						ids = append(ids, created)
						want = strings.ReplaceAll(want, "<task>", created)
					}
					if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(plain), " ") != want {
						t.Fatalf("receipt: %#v; want %q", got, want)
					}
					if strings.ContainsRune(got.stdout, '\x1b') != transport.colour {
						t.Fatalf("colour=%t: %q", transport.colour, got.stdout)
					}
					if transport.colour {
						if !strings.HasPrefix(got.stdout, "\033[32m✓ ") {
							t.Fatalf("missing success role: %q", got.stdout)
						}
						for _, id := range ids {
							if !strings.Contains(got.stdout, "\033[36m"+id+"\033[0m") {
								t.Errorf("missing ID role for %s: %q", id, got.stdout)
							}
						}
					}
					width := 72
					if transport.screen != nil {
						width = transport.screen.Width
					}
					for _, line := range strings.Split(strings.TrimSuffix(plain, "\n"), "\n") {
						if display.VisibleWidth(line) > width {
							t.Errorf("line exceeds %d: %q", width, line)
						}
					}
				})
			}
		})
	}
}

func reviewReceiptFixture(t *testing.T, name string) (*statusFixture, []string, string, []string) {
	t.Helper()
	f := reviewFixture(t)
	in := reviewInput()
	in["findings"] = []any{reviewFinding("minor")}
	if name == "changes" {
		in["verdict"] = "CHANGES"
		in["findings"] = []any{reviewFinding("major")}
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "review.json")
	writeBackupTestFile(t, path, string(raw))
	args := []string{"review", "record", "FID-9f13aa", "--input", path, "--actor", "human:courier", "--idempotency-key", "receipt"}
	fields, _ := lifecycleResult(t, f.run(append([]string{"--json"}, args...)...), "review.record")
	round := fields["round"].(map[string]any)
	id := round["id"].(string)
	if name == "record" || name == "changes" {
		return f, args, "✓ Recorded review " + id + " · primary · " + round["verdict"].(string), []string{id}
	}
	id = round["findings"].([]any)[0].(map[string]any)["id"].(string)
	text := strings.Repeat("Keep every recorded word ", 5) + "end\n\x1b[2J"
	flag, value, verb := "--text", text, "Answered"
	switch name {
	case "defer":
		flag, verb = "--title", "Deferred"
	case "close":
		flag, verb = "--reason", "Closed"
	}
	args = []string{"finding", name, id, "--actor", "human:mark", flag, value}
	ids := []string{id}
	want := "✓ " + verb + " " + id + " · " + cli.EscapeControlText(text)
	switch name {
	case "close":
		args = append(args, "--idempotency-key", "close-receipt")
		closed, _ := lifecycleResult(t, f.run(append([]string{"--json"}, args...)...), "finding.close")
		decision := closed["decision_id"].(string)
		ids = append(ids, decision)
		want = "✓ Closed " + id + " · decision " + decision + " · " + cli.EscapeControlText(text)
	case "defer":
		want = "✓ Deferred " + id + " → <task> · " + cli.EscapeControlText(fmt.Sprintf("%q", text))
	}
	return f, args, want, ids
}

func TestReviewAndFindingHumanRefusals(t *testing.T) {
	t.Parallel()
	f := reviewFixture(t)
	for _, test := range []struct {
		args []string
		exit int
	}{
		{[]string{"review", "record", "FID-9f13aa", "--input", "-", "--actor", "service:ci", "--idempotency-key", "denied"}, 5},
		{[]string{"review", "post", "RND-unknown"}, 2},
		{[]string{"finding", "answer", "RND-unknown-1", "--actor", "human:mark", "--text", "Fixed"}, 2},
		{[]string{"finding", "close", "RND-unknown-1", "--actor", "agent:builder", "--reason", "Fixed"}, 5},
		{[]string{"finding", "defer", "RND-unknown-1", "--actor", "human:mark", "--title", "Later"}, 2},
	} {
		t.Run(strings.Join(test.args[:2], " "), func(t *testing.T) {
			before := reviewProjection(t, f)
			for _, noColor := range []string{"", "NO_COLOR=1"} {
				got := runPersonReceiptTerminal(t, f, test.args, nil, noColor)
				plain := regexp.MustCompile("\033\\[[0-9;]*m").ReplaceAllString(got.stderr, "")
				if cli.ExitCode(got.err) != test.exit || got.stdout != "" || !strings.HasPrefix(plain, "✗ error: ") || !strings.Contains(plain, "reason: ") ||
					strings.ContainsRune(got.stderr, '\x1b') != (noColor == "") || reviewProjection(t, f) != before {
					t.Fatalf("refusal: %#v", got)
				}
			}
		})
	}
}

func TestJudgeRecordReceiptTransports(t *testing.T) {
	t.Parallel()
	for _, revealed := range []bool{false, true} {
		t.Run(fmt.Sprintf("revealed=%t", revealed), func(t *testing.T) {
			t.Parallel()
			f, task := judgeReady(t)
			in := judgeInput("HOLD")
			reason := strings.Repeat("Keep the judge evidence ", 5) + "sentinel\n\x1b[2J"
			in["reason"] = reason
			fields, _ := lifecycleResult(t, recordReviewTask(t, f, in, "judge-receipt", "agent:sol-judge", task), "review.record")
			id := fields["round"].(map[string]any)["id"].(string)
			text := "Judge call recorded and sealed"
			if revealed {
				lifecycleResult(t, f.run("--json", "hold", task, "--actor", "human:mark", "--reason", "Inspect this change"), "task.hold")
				text = "Judge HOLD: " + reason + "; human:mark: HOLD (Inspect this change); calls agree; recommended lane assured (shadow only): sealed lane sentinel"
			}
			raw, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "judge.json")
			writeBackupTestFile(t, path, string(raw))
			args := []string{"review", "record", task, "--input", path, "--actor", "agent:sol-judge", "--idempotency-key", "judge-receipt"}
			for _, transport := range []struct {
				screen  *display.Screen
				noColor string
				colour  bool
			}{
				{nil, "", false},
				{&display.Screen{Width: 53, Height: 1}, "", true},
				{&display.Screen{Width: 53, Height: 1}, "NO_COLOR=1", false},
			} {
				got := runPersonReceiptTerminal(t, f, args, transport.screen, transport.noColor)
				plain := regexp.MustCompile("\033\\[[0-9;]*m").ReplaceAllString(got.stdout, "")
				want := "✓ Recorded review " + id + " · " + cli.EscapeControlText(text)
				if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(plain), " ") != want || strings.ContainsRune(got.stdout, '\x1b') != transport.colour {
					t.Fatalf("judge receipt: %#v; want %q", got, want)
				}
				if transport.colour && (!strings.HasPrefix(got.stdout, "\033[32m✓ ") || !strings.Contains(got.stdout, "\033[36m"+id+"\033[0m")) {
					t.Fatalf("missing judge success/ID role: %q", got.stdout)
				}
				if !revealed && (strings.Contains(plain, "sentinel") || strings.Contains(plain, "HOLD")) {
					t.Fatalf("sealed payload leaked: %q", got.stdout)
				}
				width := 72
				if transport.screen != nil {
					width = transport.screen.Width
				}
				for _, line := range strings.Split(strings.TrimSuffix(plain, "\n"), "\n") {
					if display.VisibleWidth(line) > width {
						t.Errorf("judge receipt exceeds %d: %q", width, line)
					}
				}
			}
		})
	}
}
