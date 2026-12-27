package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/spf13/cobra"
)

func TestEpicHumanValidationReceipts(t *testing.T) {
	t.Parallel()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	claim := strings.Repeat("Keep every word of the claim ", 4) + "sentinel\n\x1b[2J"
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
		verb := map[string]string{"add": "Added validation", "update": "Updated validation", "remove": "Removed validation", "pass": "Passed validation"}[action]
		want := "✓ " + verb + " " + epic + " · V1 · " + cli.EscapeControlText(claim)
		got := f.runWithEpicTerminals(args...)
		if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(got.stdout), " ") != want {
			t.Fatalf("%s receipt = %#v; want %q", action, got, want)
		}
		assertEpicOutputWidth(t, got.stdout, 72)
		after := startEventCount(t, f.workspace)
		if again := f.runWithEpicTerminals(args...); again != got || startEventCount(t, f.workspace) != after {
			t.Fatalf("%s retry = %#v; original %#v", action, again, got)
		}
	}
	// A pass retry describes the recorded revision, even after removal.
	got := f.runWithEpicTerminals("epic", "validation", "pass", epic, "V1", "--actor", "human:mark", "--reason", "Reviewed", "--idempotency-key", "pass")
	if got.err != nil || !strings.Contains(strings.Join(strings.Fields(got.stdout), " "), cli.EscapeControlText(claim)) {
		t.Fatalf("pass retry after removal = %#v", got)
	}
}

func TestEpicHumanVerifyOutcomes(t *testing.T) {
	t.Parallel()
	for _, checks := range []int{0, 2} {
		t.Run(fmt.Sprint(checks), func(t *testing.T) {
			t.Parallel()
			f, epic := newEpicCancellationFixture(t)
			f.clock = time.Now
			appendPolicy(t, f.workspace, "\n[checks.good]\nrun=['true']\ntimeout='5s'\n[checks.bad]\nrun=['false']\ntimeout='5s'\n")
			commit := policyCommit(t, f.workspace)
			identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", commit)
			for _, name := range []string{"good", "bad"}[:checks] {
				lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", name+" claim", "--verifier", "check:"+name, "--actor", "agent:builder", "--idempotency-key", name), "epic.validation.add")
			}
			args := []string{"epic", "validation", "verify", epic, "--actor", "agent:builder", "--idempotency-key", "verify"}
			got := f.run(args...)
			want := "✓ Recorded verification " + epic + "\n"
			if checks == 0 {
				want += "○ No check validations\n"
			} else {
				want += "✓ V1 passed · " + commit + " · good claim\n✗ V2 failed · " + commit + " · bad claim\n"
			}
			if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(got.stdout), " ") != strings.Join(strings.Fields(want), " ") {
				t.Fatalf("verification = %#v; want %q", got, want)
			}
			// Display an old batch using its claims, after editing and removal.
			if checks > 0 {
				lifecycleResult(t, f.run("--json", "epic", "validation", "update", epic, "V1", "--claim", "new claim", "--verifier", "check:good", "--actor", "agent:builder", "--idempotency-key", "edit"), "epic.validation.update")
				lifecycleResult(t, f.run("--json", "epic", "validation", "remove", epic, "V2", "--actor", "agent:builder", "--idempotency-key", "remove"), "epic.validation.remove")
			}
			before := startEventCount(t, f.workspace)
			if again := f.run(args...); again != got || startEventCount(t, f.workspace) != before {
				t.Fatalf("verification retry = %#v; original %#v", again, got)
			}
		})
	}
}

func TestEpicHumanPreview(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		width int
		empty bool
	}{
		{"default", 72, false},
		{"empty", 72, true},
		{"60 columns", 60, false},
		{"120 columns", 120, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := epicOutputPlan(tc.empty)
			var out, errout bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&out)
			cmd.SetErr(&errout)
			cmd.SetContext(context.WithValue(context.Background(), displayEnvironmentKey{}, displayEnvironment{
				screen: func(io.Writer) *display.Screen {
					if tc.width == 72 {
						return nil
					}
					return &display.Screen{Width: tc.width, Height: 1}
				},
			}))
			if err := writeEpicPreview(cmd, p); err != nil {
				t.Fatal(err)
			}
			assertEpicPreview(t, errout.String(), p, tc.width)
			if out.Len() != 0 || strings.ContainsRune(errout.String(), '\x1b') {
				t.Fatalf("preview streams/colour = %q, %q", out.String(), errout.String())
			}
		})
	}
}

func epicOutputPlan(empty bool) epicplan.Plan {
	p := epicplan.Plan{EpicID: "FID-123456"}
	if !empty {
		p.Tasks = []epicplan.Task{
			{ID: "FID-111111", Kind: "task", Title: strings.Repeat("Long task title ", 6) + "sentinel\n\x1b[2J", State: "in_progress", Lane: "standard", Accept: true},
			{ID: "FID-222222", Kind: "subtask", Title: "A subtask", State: "todo", Accept: true},
			{ID: "FID-333333", Kind: "task", Title: "Unset lane", State: "cancelled"},
			{ID: "FID-444444", Kind: "task", Title: "Write the recipe", State: "done", Lane: "routine"},
			{ID: "FID-555555", Kind: "task", Title: "Review the plan", State: "in_review", Lane: "assured"},
			{ID: "FID-666666", Kind: "task", Title: "Cancelled review", State: "cancelled", Lane: "assured"},
		}
		p.Validations = []epicplan.Validation{{ID: "V1", Claim: strings.Repeat("Every claim word ", 6) + "sentinel", Verifier: "human", Recipe: "docs/a long recipe directory/fixture with spaces.md"}}
		first, second := 1, 2
		p.Binding.Snapshot = &epicplan.Snapshot{
			Scheduling: "prioritised",
			BlockedBy:  []string{"FID-777777"},
			Tasks: []epicplan.TaskBinding{
				{ID: "FID-111111", Kind: "task", ParentID: p.EpicID, Lane: "standard", Priority: &first, Criteria: []epicplan.Criterion{{ID: "AC-123456", Ordinal: 1, Text: "Keep every word of the requirement"}}},
				{ID: "FID-222222", Kind: "subtask", ParentID: "FID-111111"},
				{ID: "FID-333333", Kind: "task", ParentID: p.EpicID},
				{ID: "FID-444444", Kind: "task", ParentID: p.EpicID, Lane: "routine", Priority: &second, Blocks: []string{"FID-555555"}},
				{ID: "FID-555555", Kind: "task", ParentID: p.EpicID, Lane: "assured", Priority: &second, BlockedBy: []string{"FID-444444"}},
				{ID: "FID-666666", Kind: "task", ParentID: p.EpicID, Lane: "assured"},
			},
			Validations: p.Validations,
		}
	}
	return p
}

func assertEpicPreview(t *testing.T, text string, p epicplan.Plan, width int) {
	t.Helper()
	if !strings.HasPrefix(text, "╭ fid epic approve ") || !strings.HasSuffix(text, display.BottomBorder(width)+"\nType "+p.EpicID+" to approve: ") {
		t.Fatalf("preview frame/prompt = %q", text)
	}
	assertEpicOutputWidth(t, text, width)
	flat := strings.Join(strings.Fields(text), " ")
	for _, part := range []string{"Approve epic " + p.EpicID, "PLAN", "VALIDATIONS:"} {
		if !strings.Contains(flat, part) {
			t.Errorf("preview missing %q: %s", part, text)
		}
	}
	if len(p.Tasks) == 0 {
		if !strings.Contains(text, "○ No tasks") || !strings.Contains(text, "○ No validations") {
			t.Fatalf("empty preview = %s", text)
		}
		return
	}
	for _, part := range []string{cli.EscapeControlText(p.Validations[0].Claim), p.Validations[0].Recipe} {
		if !strings.Contains(flat, part) {
			t.Errorf("preview lost %q: %s", part, text)
		}
	}
	assertGolden(t, filepath.Join("epic-approve", fmt.Sprintf("preview-%d.txt", width)), text)
}

func assertEpicOutputWidth(t *testing.T, text string, width int) {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if display.VisibleWidth(line) > width {
			t.Errorf("line exceeds %d: %q", width, line)
		}
	}
}

func TestEpicCommandHelpWording(t *testing.T) {
	t.Parallel()
	cmd := newEpicCommandWithTerminal(nil)
	for _, path := range []string{"approve", "validation add", "validation update", "validation remove", "validation pass", "validation verify"} {
		leaf, _, err := cmd.Find(strings.Fields(path))
		if err != nil || strings.HasSuffix(leaf.Short, ".") || strings.HasPrefix(leaf.Short, "Change ") {
			t.Errorf("%s help = %q, %v", path, leaf.Short, err)
		}
	}
}
