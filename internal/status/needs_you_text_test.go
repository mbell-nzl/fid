package status

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/issues"
)

func TestNeedsYouNamesEverySubject(t *testing.T) {
	t.Parallel()
	options, tasks := snapshotWorkspace(t)
	result, err := Build(options)
	if err != nil {
		t.Fatal(err)
	}
	id := tasks[0].ID
	for _, tc := range []struct {
		kind, summary, reason string
	}{
		{"accept", id + ", created by agent:orchestrator, waits for you to accept it", "created by agent:orchestrator, waits for you to accept it"},
		{"epic-approval", id + " plan approval is missing", "plan approval is missing"},
		{"epic-validation-pass", id + " V1 human: missing", "V1 human: missing"},
		{"epic-validation-verify", id + " V2 check:test: stale", "V2 check:test: stale"},
		{"epic-ready-to-close", id + " has no open tasks and is ready to close", "has no open tasks and is ready to close"},
		{"approval", id + ": approve, then merge PR #63", "approve, then merge PR #63"},
		{"merge", id + ": merge PR #63", "merge PR #63"},
		{"held", id + ": held by human:mark: Check the fixture", "held by human:mark: Check the fixture"},
		{"default-conflict", id + ": PR no longer merges into origin/main", "PR no longer merges into origin/main"},
		{"default-behind", id + ": PR base is behind origin/main", "PR base is behind origin/main"},
		{"rework-cap", id + " reached its rework cap", "reached its rework cap"},
		{"waiting-for-you", id + " is waiting for you: Which option?", "is waiting for you: Which option?"},
		{"worktree-missing", id + " is kept for a worktree that no longer exists: /w/old", "is kept for a worktree that no longer exists: /w/old"},
		{"hold-lapsed", id + " stopped: agent:builder's hold lapsed", "stopped: agent:builder's hold lapsed"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			t.Parallel()
			r := result
			r.NeedsYou = []NeedsYouItem{{Kind: tc.kind, Summary: tc.summary, Subject: &Subject{Type: "issue", ID: id}}}
			lane, fieldCount := "[standard]  ", 5
			if strings.HasPrefix(tc.kind, "epic-") {
				r.lanes = nil
				r.NeedsYou[0].Subject.Type = "epic"
				lane, fieldCount = "", 4
			}
			got := writeText(t, r, display.Renderer{}, false)
			want := "  NEEDS YOU\n  ✗ " + id + "  " + lane + "First task\n    " + tc.reason + "\n"
			if !strings.Contains(got, want) {
				t.Fatalf("missing subject and reason %q:\n%s", want, got)
			}
			raw, err := json.Marshal(r.Fields()["needs_you"])
			if err != nil {
				t.Fatal(err)
			}
			var items []map[string]any
			if err := json.Unmarshal(raw, &items); err != nil || len(items) != 1 || len(items[0]) != fieldCount || items[0]["summary"] != tc.summary {
				t.Fatalf("NEEDS YOU JSON changed: %s, %v", raw, err)
			}
			if fieldCount == 5 && items[0]["lane"] != "standard" {
				t.Fatalf("NEEDS YOU JSON has wrong lane: %s", raw)
			}
		})
	}
}

func TestNeedsYouCommandsAreSeparateAndComplete(t *testing.T) {
	t.Parallel()
	id := "FID-a00001"
	accept := "fid accept " + id + " --actor human:<name>"
	cancel := "fid issue transition " + id + " --to cancelled --actor human:<name> --reason <text> --idempotency-key <key>"
	allow := "fid rework allow " + id + " --rounds <n> --actor human:<name> --reason <text>"
	takeover := "fid takeover " + id + " --actor human:<name> --reason <text>"
	for _, tc := range []struct {
		kind, action string
		commands     []string
	}{
		{"accept", accept + " or " + cancel, []string{accept, cancel}},
		{"rework-cap", allow + " or " + takeover + " or " + strings.TrimSuffix(cancel, " --idempotency-key <key>"), []string{allow, takeover, strings.TrimSuffix(cancel, " --idempotency-key <key>")}},
		{"worktree-missing", `fid takeover ` + id + ` --actor human:<name> --reason "<why>"`, []string{`fid takeover ` + id + ` --actor human:<name> --reason "<why>"`}},
		{"default-conflict", "fid next --claim in the builder's worktree", []string{"fid next --claim --actor <actor> --model <family>/<model>"}},
		{"default-behind", "fid next --claim in the builder's worktree", []string{"fid next --claim --actor <actor> --model <family>/<model>"}},
		{"backup", "fix or remove /backup/record, then fid backup", []string{"fix or remove /backup/record", "fid backup"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			t.Parallel()
			for _, width := range []int{display.MinBoxWidth, display.DefaultBoxWidth, 180} {
				r := Result{GeneratedAt: testAt, Backup: Backup{State: "needs-you"}, NeedsYou: []NeedsYouItem{{Kind: tc.kind, Summary: "Reason", NextAction: &tc.action}}}
				var out bytes.Buffer
				if err := WriteText(&out, r, display.Renderer{}, false, width); err != nil {
					t.Fatal(err)
				}
				var commands []string
				for _, line := range strings.Split(out.String(), "\n") {
					switch {
					case strings.HasPrefix(line, "      → "):
						commands = append(commands, strings.TrimSuffix(strings.TrimPrefix(line, "      → "), " \\"))
					case strings.HasPrefix(line, commandIndent):
						commands[len(commands)-1] += " " + strings.TrimSuffix(strings.TrimSpace(line), " \\")
					}
				}
				if strings.Join(commands, "\n") != strings.Join(tc.commands, "\n") {
					t.Fatalf("width %d: commands = %q, want %q:\n%s", width, commands, tc.commands, out.String())
				}
			}
		})
	}
}

func TestNeedsYouTitleAtNarrowWidth(t *testing.T) {
	t.Parallel()
	continuation := "\n" + strings.Repeat(" ", 28)
	for _, tc := range []struct{ name, title, shown string }{
		{"long word", strings.Repeat("a", 70), strings.Repeat(strings.Repeat("a", 23)+continuation, 3) + "a"},
		{"escape at wrap", strings.Repeat("a", 21) + "\nmore", strings.Repeat("a", 21) + `\n` + continuation + "more"},
		{"short escape", "A\nB", `A\nB`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			options, _ := snapshotWorkspace(t)
			created, err := issues.Create(issues.CreateOptions{WorkspaceRoot: options.WorkspaceRoot, MigrationsFS: options.MigrationsFS,
				Kind: "task", Title: tc.title, Lane: snapshotLane(), Actor: "agent:orchestrator", IdempotencyKey: "accept"})
			if err != nil {
				t.Fatal(err)
			}
			result, err := Build(options)
			if err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			if err := WriteText(&output, result, display.Renderer{}, false, display.MinBoxWidth); err != nil {
				t.Fatal(err)
			}
			want := "  NEEDS YOU\n  ✗ " + created.ID + "  [standard]  " + tc.shown + "\n    created by agent:orchestrator, waits for you to\n    accept it\n"
			if !strings.Contains(output.String(), want) {
				t.Fatalf("missing narrow subject and wrapped reason %q:\n%s", want, output.String())
			}
			assertNoRawControls(t, output.String())
		})
	}
}

func TestNeedsYouHiddenSubjectUsesSnapshotTitle(t *testing.T) {
	t.Parallel()
	options, tasks := snapshotWorkspace(t)
	created, err := issues.Create(issues.CreateOptions{WorkspaceRoot: options.WorkspaceRoot, MigrationsFS: options.MigrationsFS,
		Kind: "subtask", Title: "Original subtask", ParentID: &tasks[0].ID, Actor: "agent:orchestrator", IdempotencyKey: "subtask"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := build(options, func() {
		title := "Renamed subtask"
		if _, err := issues.Update(issues.UpdateOptions{WorkspaceRoot: options.WorkspaceRoot, MigrationsFS: options.MigrationsFS,
			ID: created.ID, Title: &title, Actor: "human:mark", IdempotencyKey: "rename"}); err != nil {
			t.Fatal(err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"  ✗ " + created.ID + "  Original subtask\n", "    created by agent:orchestrator"} {
		if got := writeText(t, result, display.Renderer{}, false); !strings.Contains(got, want) || strings.Contains(got, "Renamed subtask") {
			t.Fatalf("missing snapshot subject %q:\n%s", want, got)
		}
	}
	later, err := Build(options)
	if err != nil {
		t.Fatal(err)
	}
	if got := writeText(t, later, display.Renderer{}, false); !strings.Contains(got, "  ✗ "+created.ID+"  Renamed subtask\n") {
		t.Fatalf("later status lost the updated subject:\n%s", got)
	}
}

func TestStatusListSpacing(t *testing.T) {
	t.Parallel()
	r := Result{GeneratedAt: testAt, Backup: Backup{State: "needs-you"},
		NeedsYou: []NeedsYouItem{{Kind: NeedsYouBackup, Summary: "First reason"}, {Kind: NeedsYouBackup, Summary: "Second reason"}},
		Merged:   []MergedTask{{ID: "FID-m1", Title: "First merge", Done: true}, {ID: "FID-m2", Title: "Second merge", Done: true}},
		Ready: issues.OverviewSection{Epics: []issues.OverviewEpic{
			textEpic("FID-e1", issues.EpicToDo, 0, 2, todo("FID-a", 2)...),
			textEpic("FID-e2", issues.EpicToDo, 0, 1, todo("FID-b", 1)...),
			textEpic("FID-e3", issues.EpicToDo, 0, 0),
		}}}
	got := writeText(t, r, display.Renderer{}, false)
	for _, want := range []string{
		"\n\n  NEEDS YOU\n  ✗ Backup\n    First reason\n\n  ✗ Backup\n    Second reason\n\n  MERGED",
		"no judge\n\n  ✓ FID-m2",
		"no judge\n\n  READY\n  ◆ FID-e1",
		"\n      ○ FID-a-01", "\n      ○ FID-a-02",
		"Title of FID-a-02\n\n  ◆ FID-e2", "Title of FID-b-01\n\n  ◆ FID-e3",
		"no tasks\n╰",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing spacing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\n\n      ○") || strings.Contains(got, "\n\n\n") {
		t.Fatalf("extra blank lines:\n%s", got)
	}
}
