package main

import (
	"bytes"
	"context"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/spf13/cobra"
)

func TestIssueMutationReceipts(t *testing.T) {
	t.Parallel()
	lane, decision := "standard", "PDN-cancel"
	for _, test := range []struct {
		name   string
		render func(*cobra.Command) error
		want   string
	}{
		{"create", func(cmd *cobra.Command) error {
			return renderIssueCreateSuccess(cmd, issues.CreateResult{ID: "FID-task", Kind: "task", Title: "Plan work", Lane: &lane})
		}, "✓ Created FID-task · (task) \"Plan work\" · Standard\n"},
		{"update", func(cmd *cobra.Command) error {
			return renderIssueUpdateSuccess(cmd, issues.UpdateResult{ID: "FID-task", Changes: []issues.FieldChange{
				{Field: "labels", From: []string{"api"}, To: []string{}},
				{Field: "priority", From: nil, To: 2},
				{Field: "spec_md_path", From: "old.md", To: "new.md"},
				{Field: "title", From: "Before", To: "After"},
			}})
		}, "✓ Updated FID-task · 4 fields changed\n  labels [api] → []\n  priority (none) → 2\n  spec-md \"old.md\" → \"new.md\"\n  title \"Before\" → \"After\"\n"},
		{"lane update", func(cmd *cobra.Command) error {
			return renderIssueUpdateSuccess(cmd, issues.UpdateResult{ID: "FID-task", Changes: []issues.FieldChange{{Field: "lane", From: nil, To: lane}}})
		}, "✓ Updated FID-task · Standard\n  lane (none) → \"standard\"\n"},
		{"no changes", func(cmd *cobra.Command) error {
			return renderIssueUpdateSuccess(cmd, issues.UpdateResult{ID: "FID-task"})
		}, "✓ Updated FID-task · no changes\n"},
		{"transition", func(cmd *cobra.Command) error {
			return renderIssueTransitionSuccess(cmd, issues.TransitionResult{ID: "FID-sub", FromState: "todo", ToState: "in_progress"})
		}, "✓ Transitioned FID-sub · to do → in progress\n"},
		{"subtask cancellation", func(cmd *cobra.Command) error {
			return renderIssueTransitionSuccess(cmd, issues.TransitionResult{ID: "FID-sub", FromState: "in_progress", ToState: "cancelled"})
		}, "✓ Transitioned FID-sub · in progress → cancelled\n"},
		{"person cancellation", func(cmd *cobra.Command) error {
			return renderIssueTransitionSuccess(cmd, issues.TransitionResult{ID: "FID-task", DecisionID: &decision})
		}, "✓ Cancelled FID-task\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			cmd := &cobra.Command{}
			cmd.PersistentFlags().Bool("json", false, "")
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetContext(context.WithValue(context.Background(), displayEnvironmentKey{}, displayEnvironment{}))
			if err := test.render(cmd); err != nil || stdout.String() != test.want || stderr.Len() != 0 {
				t.Fatalf("receipt = %q, stderr %q, error %v; want %q", stdout.String(), stderr.String(), err, test.want)
			}
		})
	}
}

func TestIssueWriteCommandReceipts(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t, true)
	from := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
	to := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
	task := moveCreate(t, f, "task", from, "", "human:mark", 0)
	lifecycleResult(t, f.run("--json", "label", "add", "api", "--actor", "human:mark", "--idempotency-key", "label"), "label.add")
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"issue", "move", task, "--epic", to, "--reason", "Split backlog"}, "✓ Moved " + task + " · " + from + " → " + to + " · human:mark · Split\n  backlog\n"},
		{[]string{"issue", "ac", "add", task, "--ordinal", "1", "--text", "Keep evidence"}, ""},
		{[]string{"issue", "label", "add", task, "api"}, "✓ Added label " + task + " · \"api\"\n"},
		{[]string{"issue", "label", "remove", task, "api"}, "✓ Removed label " + task + " · \"api\"\n"},
	} {
		t.Run(strings.Join(test.args[:3], " "), func(t *testing.T) {
			args := append(test.args, "--actor", "human:mark", "--idempotency-key", strings.Join(test.args[:3], "-"))
			got := f.run(args...)
			if got.err != nil || got.stderr != "" {
				t.Fatalf("write = %#v", got)
			}
			if test.want == "" {
				id := parseAddedAcceptanceCriterionID(t, got.stdout)
				test.want = "✓ Added AC " + id + " · on " + task + " (ordinal 1): \"Keep evidence\"\n"
			}
			if got.stdout != test.want {
				t.Fatalf("receipt = %q, want %q", got.stdout, test.want)
			}
			events := startEventCount(t, f.workspace)
			if retry := f.run(args...); retry != got || startEventCount(t, f.workspace) != events {
				t.Fatalf("receipt retry = %#v, want %#v without another event", retry, got)
			}
		})
	}
}

func TestIssueWriteReceiptsLongEvidence(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t, true)
	f.screen = &display.Screen{Width: 53, Height: 1}
	f.environ = []string{"NO_COLOR=1", "PAGER=exit 99"}
	from := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
	to := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
	task := moveCreate(t, f, "task", from, "", "human:mark", 0)
	long := "Keep every word of this long value and all its evidence before showing the final word"
	path := "docs/a structured path with spaces stays whole.md"
	for index, test := range []struct {
		args []string
		want string
	}{
		{[]string{"issue", "move", task, "--epic", to, "--reason", long}, "✓ Moved " + task + " · " + from + " → " + to + " · human:mark · " + cli.EscapeControlText(long)},
		{[]string{"issue", "ac", "add", task, "--ordinal", "1", "--text", long}, ""},
		{[]string{"issue", "update", task, "--title", long, "--spec-md", path}, "✓ Updated " + task + " · 2 fields changed spec-md (none) → " + issueUpdateValue(path) + " title \"task\" → " + issueUpdateValue(long)},
	} {
		args := append(test.args, "--actor", "human:mark", "--idempotency-key", "long-"+strconv.Itoa(index))
		got := f.run(args...)
		if got.err != nil || got.stderr != "" {
			t.Fatalf("long write = %#v", got)
		}
		if test.want == "" {
			test.want = "✓ Added AC " + parseAddedAcceptanceCriterionID(t, got.stdout) + " · on " + task + " (ordinal 1): " + issueUpdateValue(long)
		}
		if strings.Join(strings.Fields(got.stdout), " ") != test.want {
			t.Fatalf("wrapped receipt lost evidence: %q, want %q", got.stdout, test.want)
		}
		for index, line := range strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n") {
			if display.VisibleWidth(line) > 53 || index > 0 && !strings.HasPrefix(line, "  ") {
				t.Fatalf("width or indentation: %q", line)
			}
		}
		if test.args[1] == "update" && len(test.args) > 5 && !strings.Contains(got.stdout, issueUpdateValue(path)) {
			t.Fatalf("structured path split: %q", got.stdout)
		}
	}
}

func TestIssueWriteRefusalsKeepOutcomes(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t, true)
	epic := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
	task := moveCreate(t, f, "task", epic, "", "human:mark", 0)
	for _, args := range [][]string{
		{"issue", "create", "--kind", "task", "--title", "Invalid priority", "--priority", "8"},
		{"issue", "update", "FID-missing", "--title", "Missing"},
		{"issue", "update", task, "--title", "task"},
		{"issue", "transition", task, "--to", "in_progress"},
		{"issue", "move", task, "--epic", epic, "--reason", "Same epic"},
		{"issue", "ac", "add", epic, "--ordinal", "1", "--text", "Unsupported kind"},
		{"issue", "label", "add", task, "missing"},
		{"issue", "label", "remove", task, "missing"},
	} {
		t.Run(strings.Join(args[:3], " "), func(t *testing.T) {
			args = append(args, "--actor", "human:mark", "--idempotency-key", "refused")
			events := startEventCount(t, f.workspace)
			json := f.run(append([]string{"--json"}, args...)...)
			got := f.run(args...)
			if got.err == nil || json.err == nil || got.stdout != "" || json.stdout != "" ||
				!strings.HasPrefix(got.stderr, "✗ error: ") || !strings.Contains(got.stderr, "\n  reason: ") ||
				cli.ExitCode(got.err) != cli.ExitCode(json.err) || startEventCount(t, f.workspace) != events {
				t.Fatalf("refusal = %#v, JSON %#v; want matching stderr-only failures without another event", got, json)
			}
		})
	}
}

func TestIssueReceiptWrapsFullValues(t *testing.T) {
	t.Parallel()
	title := "Keep every word of this long title with controls \x1b[2J and a final word"
	for _, test := range []struct {
		name   string
		screen *display.Screen
		width  int
	}{
		{"pipe", nil, 72}, {"narrow", &display.Screen{Width: 20, Height: 1}, 53}, {"wide", &display.Screen{Width: 140, Height: 1}, 140},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var stdout bytes.Buffer
			cmd := &cobra.Command{}
			cmd.PersistentFlags().Bool("json", false, "")
			cmd.SetOut(&stdout)
			cmd.SetContext(context.WithValue(context.Background(), displayEnvironmentKey{}, displayEnvironment{
				environ: []string{"NO_COLOR=1", "PAGER=exit 99"}, screen: func(io.Writer) *display.Screen { return test.screen },
			}))
			if err := renderIssueCreateSuccess(cmd, issues.CreateResult{ID: "FID-task", Kind: "task", Title: title}); err != nil {
				t.Fatal(err)
			}
			got := stdout.String()
			want := `✓ Created FID-task · (task) "Keep every word of this long title with controls \x1b[2J and a final word"`
			if strings.Join(strings.Fields(got), " ") != want {
				t.Fatalf("wrapped receipt lost evidence: %q, want %q", got, want)
			}
			for index, line := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
				if display.VisibleWidth(line) > test.width || index > 0 && !strings.HasPrefix(line, "  ") {
					t.Fatalf("width or indentation: %q (width %d)", line, test.width)
				}
			}
		})
	}
}
