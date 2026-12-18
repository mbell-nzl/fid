package main

import (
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

const readRowTitle = "Read long titles and escape controls before cutting the title at the available terminal width "
const readRowCriterion = "Keep every word of a long acceptance criterion while wrapping its continuation under the criterion text"

func readRowsFixture(t *testing.T) *statusFixture {
	t.Helper()
	f := cloneStatusFixture(t, 100*time.Hour)
	f.environ = []string{"PAGER=cat"}
	f.seed([]readyCommandRow{
		statusEpic(terminalEpic, "Planning", "todo", nil),
		statusTask("FID-71a0c2", "Active", "in_progress", stringPointer(terminalEpic), nil, nil),
		statusTask("FID-9f13aa", "Review", "in_review", stringPointer(terminalEpic), nil, nil),
		statusTask("FID-aa01b2", "Finished", "done", stringPointer(terminalEpic), nil, nil),
		statusTask("FID-bb01b2", "Stopped", "cancelled", stringPointer(terminalEpic), nil, nil),
		statusTask("FID-cc01b2", "\x1b[2J\n"+strings.Repeat(readRowTitle, 3), "todo", stringPointer(terminalEpic), nil, nil),
	}, nil)
	f.detail(showDetail{id: "FID-71a0c2", criteria: []string{readRowCriterion, "Escape \x1b[2J\ncontrols"}})
	conn, err := fiddb.Open(filepath.Join(config.LedgerDir(f.workspace), config.DatabaseFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, conn)
	for index, stamp := range []string{"2026-11-07T09:00:00Z", "2026-11-08T09:00:00Z"} {
		if _, err := conn.Exec(`INSERT INTO activity_log (id, journal_event_id, ref_type, ref_id, event, occurred_at) VALUES (?, ?, 'issue', 'FID-71a0c2', 'issue_updated', ?)`,
			[]string{"ACT-first", "ACT-second"}[index], "EVT-read-rows", stamp); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func TestIssueReadRowsHuman(t *testing.T) {
	t.Parallel()
	f := readRowsFixture(t)
	for _, test := range []struct{ id, want string }{
		{terminalEpic, "◆ " + terminalEpic + "  Planning                                to do\n"},
		{"FID-71a0c2", "● FID-71a0c2  Active                                         in progress\n"},
		{"FID-9f13aa", "● FID-9f13aa  Review                                           in review\n"},
		{"FID-aa01b2", "✓ FID-aa01b2  Finished                                              done\n"},
		{"FID-bb01b2", "✗ FID-bb01b2  Stopped                                          cancelled\n"},
	} {
		t.Run(test.id, func(t *testing.T) {
			got := f.run("issue", "get", test.id)
			if got.err != nil || got.stderr != "" || got.stdout != test.want {
				t.Fatalf("get = %#v, want %q", got, test.want)
			}
		})
	}
	got := f.run("issue", "list", "--order", "created")
	if got.err != nil || got.stderr != "" || strings.Contains(got.stdout, " | ") {
		t.Fatalf("list = %#v", got)
	}
	for _, line := range strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n") {
		if display.VisibleWidth(line) != 72 {
			t.Fatalf("list row width = %d, want 72: %q", display.VisibleWidth(line), line)
		}
	}
}

func TestIssueReadRowsWidthAndEscaping(t *testing.T) {
	t.Parallel()
	f := readRowsFixture(t)
	for _, args := range [][]string{{"issue", "get", "FID-cc01b2"}, {"issue", "list", "--status", "todo"}} {
		originalJSON := f.run(append([]string{"--json"}, args...)...)
		for _, test := range []struct {
			screen *display.Screen
			width  int
		}{{nil, 72}, {&display.Screen{Width: 20, Height: 200}, 53}, {&display.Screen{Width: 140, Height: 200}, 140}} {
			f.screen = test.screen
			got := f.run(args...)
			if got.err != nil || got.stderr != "" || !strings.Contains(got.stdout, `\u001b[2J\n`) || !strings.Contains(got.stdout, "…") || strings.Contains(got.stdout, "\x1b") {
				t.Fatalf("escaped, cut rows = %#v", got)
			}
			for _, line := range strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n") {
				if display.VisibleWidth(line) != test.width {
					t.Fatalf("row width = %d, want %d: %q", display.VisibleWidth(line), test.width, line)
				}
			}
			if got := f.run(append([]string{"--json"}, args...)...); got != originalJSON {
				t.Fatalf("width changed JSON: %#v, want %#v", got, originalJSON)
			}
		}
	}
}

func TestIssueACReadRowsHuman(t *testing.T) {
	t.Parallel()
	f := readRowsFixture(t)
	f.screen = &display.Screen{Width: 53, Height: 200}
	got := f.run("issue", "ac", "list", "FID-71a0c2")
	want := "1. Keep every word of a long acceptance criterion\n   while wrapping its continuation under the\n   criterion text\n2. Escape \\u001b[2J\\ncontrols\n"
	if got.err != nil || got.stderr != "" || got.stdout != want {
		t.Fatalf("criteria = %#v, want %q", got, want)
	}
}

func TestActivityReadRowsHuman(t *testing.T) {
	t.Parallel()
	f := readRowsFixture(t)
	got := f.run("activity", "list")
	want := "2026-11-07 22:00  issue updated\n22:00             issue updated\n"
	if got.err != nil || got.stderr != "" || got.stdout != want {
		t.Fatalf("activity = %#v, want %q", got, want)
	}
	json := f.run("--json", "activity", "list")
	if json.err != nil || json.stderr != "" || !strings.Contains(json.stdout, `"occurred_at":"2026-11-08T09:00:00Z"`) || !strings.Contains(json.stdout, `"event":"issue-updated"`) {
		t.Fatalf("activity JSON lost recorded time or event: %#v", json)
	}
}

func TestReadRowsLongProse(t *testing.T) {
	t.Parallel()
	f := readRowsFixture(t)
	f.screen = &display.Screen{Width: 53, Height: 200}
	conn, err := fiddb.Open(filepath.Join(config.LedgerDir(f.workspace), config.DatabaseFileName))
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, conn)
	if _, err := conn.Exec(`UPDATE acceptance_criteria SET ordinal = ordinal + 10`); err != nil {
		t.Fatal(err)
	}
	word := strings.Repeat("w", 100)
	if _, err := conn.Exec(`UPDATE acceptance_criteria SET text = text || ? WHERE ordinal = 12`, " "+word); err != nil {
		t.Fatal(err)
	}
	event := strings.Repeat("issue-updated-with-full-evidence-", 3) + "\x1b[2J\nend"
	if _, err := conn.Exec(`UPDATE activity_log SET event = ? WHERE id = 'ACT-second'`, event); err != nil {
		t.Fatal(err)
	}
	criteria := f.run("issue", "ac", "list", "FID-71a0c2")
	if criteria.err != nil || criteria.stderr != "" || !strings.HasPrefix(criteria.stdout, "11. Keep ") ||
		!strings.Contains(criteria.stdout, "\n    "+word+"\n") || !strings.Contains(criteria.stdout, `12. Escape \u001b[2J\ncontrols`) {
		t.Fatalf("long numbered criteria lost text or indentation: %#v", criteria)
	}
	activity := f.run("activity", "list")
	if activity.err != nil || activity.stderr != "" || strings.ContainsRune(activity.stdout, '\x1b') ||
		!strings.Contains(activity.stdout, `\u001b[2J\nend`) || strings.Count(activity.stdout, "issue updated") != 4 {
		t.Fatalf("long activity lost or failed to escape text: %#v", activity)
	}
	for _, line := range strings.Split(strings.TrimSuffix(activity.stdout, "\n"), "\n")[2:] {
		if !strings.HasPrefix(line, strings.Repeat(" ", 18)) || display.VisibleWidth(line) > 53 {
			t.Fatalf("activity continuation lost its column: %q", line)
		}
	}
}

func TestReadRowsEmptyAndRefusals(t *testing.T) {
	t.Parallel()
	f := readRowsFixture(t)
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"issue", "list", "--label", "missing"}, "○ No matching issues\n"},
		{[]string{"issue", "ac", "list", "FID-9f13aa"}, "○ No acceptance criteria\n"},
		{[]string{"activity", "list", "--event", "comment-added"}, "○ No matching activity\n"},
	} {
		got := f.run(test.args...)
		if got.err != nil || got.stderr != "" || got.stdout != test.want {
			t.Fatalf("empty %v = %#v, want %q", test.args, got, test.want)
		}
	}
	for _, test := range []struct {
		args []string
		code int
	}{
		{[]string{"issue", "get", "FID-missing"}, 3}, {[]string{"issue", "ac", "list", "FID-missing"}, 3},
		{[]string{"issue", "list", "--priority", "6"}, 2}, {[]string{"activity", "list", "--since", "invalid"}, 2},
	} {
		got := f.run(test.args...)
		if got.err == nil || got.stdout != "" || !strings.HasPrefix(got.stderr, "✗ error: ") || cli.ExitCode(got.err) != test.code {
			t.Fatalf("refusal %v = %#v, want exit %d", test.args, got, test.code)
		}
	}
}

func TestReadRowsPaging(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"issue", "get", "FID-71a0c2"}, {"issue", "list"},
		{"issue", "ac", "list", "FID-71a0c2"}, {"activity", "list"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			f := readRowsFixture(t)
			piped := f.run(args...)
			json := f.run(append([]string{"--json"}, args...)...)
			record := filepath.Join(t.TempDir(), "paged")
			f.environ = []string{"PAGER=cat > " + record}
			if got := f.run(args...); got != piped {
				t.Fatalf("nonterminal read = %#v, want %#v", got, piped)
			}
			f.screen = &display.Screen{Width: 20, Height: 200}
			direct := f.run(args...)
			if direct.err != nil || direct.stderr != "" {
				t.Fatalf("direct = %#v", direct)
			}
			f.screen.Height = 1
			if got := f.run(append([]string{"--json"}, args...)...); got != json {
				t.Fatalf("JSON on a terminal = %#v, want %#v", got, json)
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
