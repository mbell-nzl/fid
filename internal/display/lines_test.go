package display

import (
	"slices"
	"strings"
	"testing"
)

func TestHouseStyleLines(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		line func(Renderer) []string
		want []string
		ansi string
	}{
		{"receipt", func(r Renderer) []string { return []string{r.Receipt("Started", "FID-123abc", "Standard")} },
			[]string{"✓ Started FID-123abc · Standard"}, "\033[32m✓ Started \033[0m\033[36mFID-123abc\033[0m\033[32m · Standard\033[0m"},
		{"receipt without detail", func(r Renderer) []string { return []string{r.Receipt("Accepted", "FID-123abc", "")} },
			[]string{"✓ Accepted FID-123abc"}, "\033[32m✓ Accepted \033[0m\033[36mFID-123abc\033[0m"},
		{"receipt without ID", func(r Renderer) []string { return []string{r.Receipt("Rebuilt", "", "3 events")} },
			[]string{"✓ Rebuilt · 3 events"}, "\033[32m✓ Rebuilt\033[0m\033[32m · 3 events\033[0m"},
		{"warning", func(r Renderer) []string { return r.Warning("Delivery pending", 72) },
			[]string{"⚠ Delivery pending"}, "\033[33m⚠ Delivery pending\033[0m"},
		{"empty", func(r Renderer) []string { return r.Muted("No labels", 72) },
			[]string{"○ No labels"}, "\033[2m○ No labels\033[0m"},
		{"cancelled", func(r Renderer) []string { return r.Muted("Approval cancelled; nothing recorded", 72) },
			[]string{"○ Approval cancelled; nothing recorded"}, "\033[2m○ Approval cancelled; nothing recorded\033[0m"},
		{"refusal summary", func(r Renderer) []string { return r.RefusalSummary("Can't start task", 72) },
			[]string{"✗ error: Can't start task"}, "\033[31m✗ error: Can't start task\033[0m"},
		{"refusal reason", func(r Renderer) []string { return r.RefusalReason("hold-not-current", "task_id=FID-123abc", 72) },
			[]string{"  reason: hold-not-current; task_id=FID-123abc"}, "\033[31m  reason: hold-not-current; task_id=FID-123abc\033[0m"},
		{"refusal without evidence", func(r Renderer) []string { return r.RefusalReason("hold-not-current", "", 72) },
			[]string{"  reason: hold-not-current"}, "\033[31m  reason: hold-not-current\033[0m"},
		{"refusal action", func(r Renderer) []string { return r.NextStep(RoleError, "fid next", 72) },
			[]string{"  → fid next"}, "\033[31m  → fid next\033[0m"},
		{"warning action", func(r Renderer) []string { return r.NextStep(RoleWarning, "fid backup", 72) },
			[]string{"  → fid backup"}, "\033[33m  → fid backup\033[0m"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := test.line(Renderer{}); !slices.Equal(got, test.want) {
				t.Fatalf("plain lines = %q, want %q", got, test.want)
			}
			if got := strings.Join(test.line(Renderer{Color: true}), "\n"); got != test.ansi {
				t.Fatalf("coloured lines = %q, want %q", got, test.ansi)
			}
		})
	}
}

func TestHouseStyleWrapsWithoutCuttingEvidence(t *testing.T) {
	t.Parallel()
	r := Renderer{}
	path := "/tmp/work tree/brief.md"
	for _, test := range []struct {
		name string
		got  []string
		want []string
	}{
		{"warning", r.Warning("One two three four", 13), []string{"⚠ One two", "  three four"}},
		{"empty", r.Muted("No matching issues found", 13), []string{"○ No matching", "  issues", "  found"}},
		{"summary", r.RefusalSummary("One two three four", 18), []string{"✗ error: One two", "         three", "         four"}},
		{"reason", r.RefusalReason("denied", "one two three", 20), []string{"  reason: denied;", "          one two", "          three"}},
		{"prose action", r.NextStep(RoleNormal, "Ask a person for help", 15), []string{"  → Ask a", "    person for", "    help"}},
		{"command action", r.NextStep(RoleNormal, "fid issue update FID-123abc --lane standard --actor human:mark", 35),
			[]string{"  → fid issue update FID-123abc \\", "    --lane standard \\", "    --actor human:mark"}},
		{"literal path", r.Warning("Read "+path+" now", 20, path), []string{"⚠ Read", "  " + path, "  now"}},
		{"command path", r.NextStep(RoleNormal, "fid show --input '"+path+"' --json", 25, "'"+path+"'"),
			[]string{"  → fid show \\", "    --input '" + path + "' \\", "    --json"}},
		{"date and time", r.Warning("Last seen 2026-12-18 09:30 today", 22), []string{"⚠ Last seen", "  2026-12-18 09:30", "  today"}},
		{"long ID", []string{r.Receipt("Accepted", strings.Repeat("x", 100), "")}, []string{"✓ Accepted " + strings.Repeat("x", 100)}},
		{"no extra refusal budget", r.RefusalReason("denied", strings.Repeat("x", 220), 20), []string{"  reason: denied;", "          " + strings.Repeat("x", 220)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if !slices.Equal(test.got, test.want) {
				t.Fatalf("lines = %q, want %q", test.got, test.want)
			}
		})
	}
}

func TestHouseStyleEscapesControlsBeforeLayoutAndColour(t *testing.T) {
	t.Parallel()
	r := Renderer{Color: true}
	path := "/tmp/a\t b"
	for _, test := range []struct {
		name string
		got  []string
		want []string
	}{
		{"receipt", []string{r.Receipt("Created\n", "FID-\x1b[31m", "title\r\t")},
			[]string{"\033[32m✓ Created\\n \033[0m\033[36mFID-\\u001b[31m\033[0m\033[32m · title\\r\\t\033[0m"}},
		{"warning with raw literal", r.Warning("Read "+path+" now", 12, path),
			[]string{"\033[33m⚠ Read\033[0m", "\033[33m  /tmp/a\\t b\033[0m", "\033[33m  now\033[0m"}},
		{"muted", r.Muted("No\nlabels", 72), []string{"\033[2m○ No\\nlabels\033[0m"}},
		{"summary", r.RefusalSummary("Bad\x1b[0m", 72), []string{"\033[31m✗ error: Bad\\u001b[0m\033[0m"}},
		{"reason", r.RefusalReason("bad\ncode", "a\tb", 72), []string{"\033[31m  reason: bad\\ncode; a\\tb\033[0m"}},
		{"action", r.NextStep(RoleError, "fid show FID-1\n2", 72), []string{"\033[31m  → fid show FID-1\\n2\033[0m"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if !slices.Equal(test.got, test.want) {
				t.Fatalf("escaped lines = %q, want %q", test.got, test.want)
			}
		})
	}
}
