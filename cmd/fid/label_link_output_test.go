package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/display"
)

const labelLinkFrom = "FID-71a0c2"
const labelLinkTo = "FID-9f13aa"

func labelLinkFixture(t *testing.T) *statusFixture {
	t.Helper()
	f := cloneStatusFixture(t, 100*time.Hour)
	f.environ = []string{"PAGER=cat"}
	f.seed([]readyCommandRow{
		statusTask(labelLinkFrom, "Source", "todo", nil, nil, nil),
		statusTask(labelLinkTo, "Destination", "todo", nil, nil, nil),
	}, nil)
	return f
}

func TestLabelHouseStyleCommands(t *testing.T) {
	t.Parallel()
	f := labelLinkFixture(t)
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"label", "list"}, "○ No labels\n"},
		{[]string{"label", "add", "api", "--colour", "#ff0000", "--description", "API work", "--actor", "human:mark", "--idempotency-key", "api"}, "✓ Created label · \"api\"\n"},
		{[]string{"label", "list"}, "api\n"},
	} {
		got := f.run(test.args...)
		if got.err != nil || got.stderr != "" || got.stdout != test.want {
			t.Fatalf("%v = %#v, want %q", test.args, got, test.want)
		}
		if test.args[1] == "add" {
			events := startEventCount(t, f.workspace)
			if retry := f.run(test.args...); retry != got || startEventCount(t, f.workspace) != events {
				t.Fatalf("retry = %#v, want %#v without another event", retry, got)
			}
		}
	}
	json, _ := lifecycleResult(t, f.run("--json", "label", "list"), "label.list")
	label := json["labels"].([]any)[0].(map[string]any)
	if label["colour"] != "#ff0000" || label["description"] != "API work" {
		t.Fatalf("label data changed: %#v", label)
	}
}

func TestLinkHouseStyleCommands(t *testing.T) {
	t.Parallel()
	f := labelLinkFixture(t)
	for index, test := range []struct {
		args []string
		want string
	}{
		{[]string{"link", "list", labelLinkFrom, "--type", "issue"}, "○ No links\n"},
		{[]string{"link", "add", labelLinkFrom, "blocks", labelLinkTo}, "✓ Linked " + labelLinkFrom + " · blocks " + labelLinkTo + "\n  inverse: " + labelLinkTo + " blocked_by " + labelLinkFrom + "\n"},
		{[]string{"link", "add", labelLinkTo, "discovered_from", labelLinkFrom}, "✓ Linked " + labelLinkTo + " · discovered_from " + labelLinkFrom + "\n  inverse: " + labelLinkFrom + " discovered " + labelLinkTo + "\n"},
		{[]string{"link", "list", labelLinkFrom, "--type", "issue"}, "outgoing  blocks           " + labelLinkTo + "\nincoming  discovered_from  " + labelLinkTo + "\n"},
		{[]string{"link", "remove", labelLinkFrom, "blocks", labelLinkTo}, "✓ Removed link " + labelLinkFrom + " · blocks " + labelLinkTo + "\n  inverse removed: " + labelLinkTo + " blocked_by " + labelLinkFrom + "\n"},
	} {
		args := test.args
		if args[1] != "list" {
			args = append(args, "--from-type", "issue", "--to-type", "issue", "--actor", "human:mark", "--idempotency-key", fmt.Sprint(index))
		}
		got := f.run(args...)
		if got.err != nil || got.stderr != "" || got.stdout != test.want {
			t.Fatalf("%v = %#v, want %q", args, got, test.want)
		}
		if args[1] != "list" {
			events := startEventCount(t, f.workspace)
			if retry := f.run(args...); retry != got || startEventCount(t, f.workspace) != events {
				t.Fatalf("retry = %#v, want %#v without another event", retry, got)
			}
		}
	}
}

func TestLabelLinkHouseStyleRefusals(t *testing.T) {
	t.Parallel()
	f := labelLinkFixture(t)
	lifecycleResult(t, f.run("--json", "label", "add", "api", "--actor", "human:mark", "--idempotency-key", "seed"), "label.add")
	for _, args := range [][]string{
		{"label", "add", "api", "--actor", "human:mark", "--idempotency-key", "duplicate"},
		{"label", "list", "--bogus"},
		{"link", "add", labelLinkFrom, "unknown", labelLinkTo, "--from-type", "issue", "--to-type", "issue", "--actor", "human:mark", "--idempotency-key", "unknown"},
		{"link", "remove", labelLinkFrom, "blocks", labelLinkTo, "--from-type", "issue", "--to-type", "issue", "--actor", "human:mark", "--idempotency-key", "missing"},
		{"link", "list", "FID-missing", "--type", "issue"},
	} {
		events := startEventCount(t, f.workspace)
		json := f.run(append([]string{"--json"}, args...)...)
		got := f.run(args...)
		if got.err == nil || json.err == nil || got.stdout != "" || json.stdout != "" ||
			!strings.HasPrefix(got.stderr, "✗ error: ") || !strings.Contains(got.stderr, "\n  reason: ") ||
			cli.ExitCode(got.err) != cli.ExitCode(json.err) || startEventCount(t, f.workspace) != events {
			t.Fatalf("refusal = %#v, JSON %#v; want matching stderr-only failures without another event", got, json)
		}
	}
}

func TestLabelHouseStyleLongNames(t *testing.T) {
	t.Parallel()
	name := strings.Repeat("Keep every word ", 7) + "last"
	for _, test := range []struct {
		name   string
		screen *display.Screen
		width  int
	}{
		{"pipe", nil, 72}, {"floor", &display.Screen{Width: 20, Height: 1}, 53}, {"wide", &display.Screen{Width: 140, Height: 1}, 140},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := labelLinkFixture(t)
			f.screen, f.environ = test.screen, []string{"NO_COLOR=1", "PAGER=exit 99"}
			for _, args := range [][]string{
				{"label", "add", name, "--actor", "human:mark", "--idempotency-key", "long"},
				{"label", "list"},
			} {
				// Lists page; keep this wrapping assertion taller than its text.
				if args[1] == "list" && f.screen != nil {
					f.screen.Height = 200
				}
				got := f.run(args...)
				want := name
				if args[1] == "add" {
					want = "✓ Created label · " + fmt.Sprintf("%q", name)
				}
				if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(got.stdout), " ") != want {
					t.Fatalf("long name = %#v, want full %q", got, want)
				}
				for index, line := range strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n") {
					if display.VisibleWidth(line) > test.width || index > 0 && !strings.HasPrefix(line, "  ") {
						t.Fatalf("width or indentation: %q (width %d)", line, test.width)
					}
				}
			}
		})
	}
}

func TestLabelLinkHouseStyleEscapesReadValues(t *testing.T) {
	t.Parallel()
	f := labelLinkFixture(t)
	id := "FID-\x1b[2J" + strings.Repeat("x", 90)
	f.seed([]readyCommandRow{statusTask(id, "Long endpoint", "todo", nil, nil, nil)}, nil)
	conn, err := fiddb.Open(filepath.Join(config.LedgerDir(f.workspace), config.DatabaseFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, conn)
	if _, err := conn.Exec(`INSERT INTO labels (name) VALUES (?)`, "api\x1b[2J\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO links (from_type, from_id, relation, to_type, to_id) VALUES ('issue', ?, 'relates_to', 'issue', ?)`, labelLinkFrom, id); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"label", "list"}, "api\\u001b[2J\\n\n"},
		{[]string{"link", "list", labelLinkFrom, "--type", "issue"}, "outgoing  relates_to\n  " + cli.EscapeControlText(id) + "\n"},
	} {
		got := f.run(test.args...)
		if got.err != nil || got.stderr != "" || got.stdout != test.want {
			t.Fatalf("escaped read = %#v, want %q", got, test.want)
		}
	}
}

func TestLinkHouseStyleLongReceipts(t *testing.T) {
	t.Parallel()
	f := labelLinkFixture(t)
	from, to := "FID-1234567890123456789", "FID-9876543210987654321"
	f.seed([]readyCommandRow{
		statusTask(from, "Long source", "todo", nil, nil, nil),
		statusTask(to, "Long destination", "todo", nil, nil, nil),
	}, nil)
	f.screen, f.environ = &display.Screen{Width: 53, Height: 1}, []string{"NO_COLOR=1", "PAGER=exit 99"}
	for _, test := range []struct{ action, verb, detail string }{
		{"add", "Linked", "inverse:"}, {"remove", "Removed link", "inverse removed:"},
	} {
		got := f.run("link", test.action, from, "blocks", to, "--from-type", "issue", "--to-type", "issue", "--actor", "human:mark", "--idempotency-key", test.action)
		want := "✓ " + test.verb + " " + from + " · blocks " + to + " " + test.detail + " " + to + " blocked_by " + from
		if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(got.stdout), " ") != want {
			t.Fatalf("long receipt = %#v, want full %q", got, want)
		}
		for index, line := range strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n") {
			if display.VisibleWidth(line) > 53 || index > 0 && !strings.HasPrefix(line, "  ") {
				t.Fatalf("width or indentation: %q", line)
			}
		}
	}
}

func TestLabelLinkHouseStylePaging(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"label", "list"}, {"link", "list", labelLinkFrom, "--type", "issue"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			f := labelLinkFixture(t)
			for _, name := range []string{"api", "core"} {
				lifecycleResult(t, f.run("--json", "label", "add", name, "--actor", "human:mark", "--idempotency-key", name), "label.add")
			}
			lifecycleResult(t, f.run("--json", "link", "add", labelLinkFrom, "relates_to", labelLinkTo, "--from-type", "issue", "--to-type", "issue", "--actor", "human:mark", "--idempotency-key", "link"), "link.add")
			piped := f.run(args...)
			json := f.run(append([]string{"--json"}, args...)...)
			record := filepath.Join(t.TempDir(), "paged")
			f.environ = []string{"PAGER=cat > " + record}
			if got := f.run(args...); got != piped {
				t.Fatalf("nonterminal read = %#v, want %#v", got, piped)
			}
			f.screen = &display.Screen{Width: 72, Height: 200}
			direct := f.run(args...)
			f.screen.Height = 1
			if got := f.run(append([]string{"--json"}, args...)...); got != json {
				t.Fatalf("terminal JSON = %#v, want %#v", got, json)
			}
			if _, err := os.Stat(record); !os.IsNotExist(err) {
				t.Fatalf("pipe, short read or JSON invoked pager: %v", err)
			}
			got := f.run(args...)
			paged, err := os.ReadFile(record)
			if got.err != nil || got.stdout != "" || got.stderr != "" || err != nil || string(paged) != direct.stdout {
				t.Fatalf("paged = %#v, record %q (%v), want %q", got, paged, err, direct.stdout)
			}
		})
	}
}
