package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestIssueListFiltersAndOrdering(t *testing.T) {
	t.Parallel()
	workspace := t.TempDir()
	clonePristineWorkspaceInto(t, workspace)

	conn, err := fiddb.Open(filepath.Join(config.LedgerDir(workspace), "fid.sqlite"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer closeCommandDB(t, conn)

	seedIssueListCommandFixture(t, workspace)

	tests := []struct {
		name    string
		args    []string
		wantIDs []string
	}{
		{
			name:    "kind and status",
			args:    []string{"--kind", "task", "--status", "todo"},
			wantIDs: []string{"FID-task01"},
		},
		{
			name:    "status category",
			args:    []string{"--status-category", "started"},
			wantIDs: []string{"FID-task02"},
		},
		{
			name:    "recorded lane",
			args:    []string{"--lane", "standard"},
			wantIDs: []string{"FID-task01", "FID-task03"},
		},
		{
			name:    "every requested label",
			args:    []string{"--label", "core", "--label", "backend"},
			wantIDs: []string{"FID-task01"},
		},
		{
			name:    "duplicate label",
			args:    []string{"--label", "core", "--label", "core"},
			wantIDs: []string{"FID-task01", "FID-task03"},
		},
		{
			name:    "literal comma in label",
			args:    []string{"--label", "area, cli"},
			wantIDs: []string{"FID-task02"},
		},
		{
			name:    "case insensitive literal title substring",
			args:    []string{"--search", "féature 50%_[a]"},
			wantIDs: []string{"FID-task02"},
		},
		{
			name: "search matches titles only",
			args: []string{"--search", "backend"},
		},
		{
			name: "existing combined filters",
			args: []string{
				"--epic", "FID-epic01",
				"--label", "core",
				"--priority", "1",
			},
			wantIDs: []string{"FID-task01"},
		},
		{
			name: "new and existing filters combined",
			args: []string{
				"--lane", "standard", "--label", "core", "--label", "backend", "--search", "bOx",
				"--epic", "FID-epic01", "--status-category", "unstarted", "--priority", "1",
			},
			wantIDs: []string{"FID-task01"},
		},
		{
			name: "existing filter excludes the new filters' match",
			args: []string{
				"--lane", "standard", "--label", "core", "--label", "backend", "--search", "bOx",
				"--epic", "FID-epic01", "--status-category", "completed", "--priority", "1",
			},
		},
		{
			name:    "deterministic order",
			args:    []string{"--kind", "task", "--order", "priority"},
			wantIDs: []string{"FID-task02", "FID-task01", "FID-task04", "FID-task03"},
		},
		{
			name:    "empty result",
			args:    []string{"--kind", "task", "--status", "cancelled"},
			wantIDs: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr := runFIDCommand(t, workspace, append([]string{"--json", "issue", "list"}, tt.args...)...)
			if stderr != "" {
				t.Fatalf("stderr = %q, want empty", stderr)
			}

			result := decodeReadEnvelope(t, stdout, "issue.list").Result
			assertArray(t, result, "issues", len(tt.wantIDs))
			if gotIDs := commandIssueListIDs(result["issues"].([]any)); !equalIssueIDs(gotIDs, tt.wantIDs) || result["count"] != float64(len(tt.wantIDs)) {
				t.Fatalf("JSON ids = %#v, count = %v, want %#v", gotIDs, result["count"], tt.wantIDs)
			}

			stdout, stderr = runFIDCommand(t, workspace, append([]string{"issue", "list"}, tt.args...)...)
			if stderr != "" {
				t.Fatalf("stderr = %q, want empty", stderr)
			}
			assertIssueListTextIDs(t, stdout, tt.wantIDs)
		})
	}
}

func assertIssueListTextIDs(t *testing.T, output string, wantIDs []string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(wantIDs) == 0 {
		if len(lines) != 1 || !strings.Contains(lines[0], "No matching issues") {
			t.Fatalf("text output = %q, want no matching issues", output)
		}
		return
	}
	if len(lines) != len(wantIDs) {
		t.Fatalf("text output = %q, want one row for each of %v", output, wantIDs)
	}
	for i, wantID := range wantIDs {
		fields := strings.Fields(lines[i])
		if len(fields) < 2 || fields[1] != wantID {
			t.Fatalf("text row = %q, want ID %s", lines[i], wantID)
		}
	}
}

func TestIssueListRejectsInvalidFilters(t *testing.T) {
	t.Parallel()
	workspace := clonePristineWorkspace(t)
	for _, args := range [][]string{
		{"--lane", "urgent"},
		{"--lane", ""},
		{"--search", ""},
		{"--search", "   "},
		{"--label", "core", "--label", ""},
	} {
		result := executeCommandForTest(workspace, append([]string{"--json", "issue", "list"}, args...)...)
		if result.err == nil || result.stdout != "" || !strings.Contains(result.stderr, "invalid argument") {
			t.Fatalf("issue list %v = %#v, want invalid flag value on stderr", args, result)
		}
		assertJSONFailureCode(t, result.stderr, "issue.list", "invalid-argument")
	}
}

func TestIssueListRejectsRetiredFormatFlag(t *testing.T) {
	t.Parallel()
	workspace := clonePristineWorkspace(t)
	if result := executeCommandForTest(workspace, "issue", "list", "--format", "json"); result.err == nil {
		t.Fatal("--format was accepted")
	}
}

func seedIssueListCommandFixture(t *testing.T, workspace string) {
	t.Helper()
	rows := []struct {
		table            string
		columns, primary []string
		values           []any
	}{
		{table: "issues", columns: strings.Fields("id kind title status workflow_id owner_role created_at updated_at"), primary: strings.Fields("id"), values: []any{
			"FID-epic01",
			"epic",
			"Phase 4 discovery",
			"todo",
			"epic-default",
			"tl",
			"2026-06-09T09:00:00Z",
			"2026-06-09T09:00:00Z",
		}},
		{table: "epic_metadata", columns: strings.Fields("issue_id scheduling"), primary: strings.Fields("issue_id"), values: []any{"FID-epic01", "sequential"}},
		{table: "labels", columns: strings.Fields("name"), primary: strings.Fields("name"), values: []any{"area, cli", "backend", "core", "docs"}},
		{table: "issues", columns: strings.Fields("id kind parent_id title status workflow_id priority sequence lane owner_role created_at updated_at"), primary: strings.Fields("id"), values: []any{
			"FID-task01",
			"task",
			"FID-epic01",
			"Inbox task",
			"todo",
			"task-default",
			1,
			2,
			"standard",
			"developer",
			"2026-06-09T09:01:00Z",
			"2026-06-09T09:03:00Z",
		}},
		{table: "issues", columns: strings.Fields("id kind parent_id title status workflow_id priority sequence lane owner_role created_at updated_at"), primary: strings.Fields("id"), values: []any{
			"FID-task02",
			"task",
			"FID-epic01",
			"Started task · FÉATURE 50%_[A]",
			"todo",
			"task-default",
			0,
			1,
			"assured",
			"developer",
			"2026-06-09T09:02:00Z",
			"2026-06-09T09:01:00Z",
		}},
		{table: "issues", columns: strings.Fields("id kind parent_id title status workflow_id priority sequence lane owner_role created_at updated_at"), primary: strings.Fields("id"), values: []any{
			"FID-task03",
			"task",
			"FID-epic01",
			"Completed task · FÉATURE 500x[A]",
			"todo",
			"task-default",
			2,
			3,
			"standard",
			"developer",
			"2026-06-09T09:03:00Z",
			"2026-06-09T09:02:00Z",
		}},
		{table: "issues", columns: strings.Fields("id kind title status workflow_id priority owner_role created_at updated_at"), primary: strings.Fields("id"), values: []any{
			"FID-task04",
			"task",
			"Backlog task",
			"todo",
			"task-default",
			1,
			"developer",
			"2026-06-09T09:01:00Z",
			"2026-06-09T09:03:00Z",
		}},
		{table: "issues", columns: strings.Fields("id kind parent_id title status workflow_id owner_role created_at updated_at"), primary: strings.Fields("id"), values: []any{
			"FID-sub01",
			"subtask",
			"FID-task02",
			"Cancelled subtask",
			"cancelled",
			"subtask-default",
			"developer",
			"2026-06-09T09:04:00Z",
			"2026-06-09T09:04:00Z",
		}},
		{table: "issue_labels", columns: strings.Fields("issue_id label"), primary: strings.Fields("issue_id label"), values: []any{
			"FID-task01", "backend",
			"FID-task01", "core",
			"FID-task02", "area, cli",
			"FID-task03", "core",
			"FID-task04", "backend",
			"FID-sub01", "docs",
		}},
	}
	effects := []journal.Effect{}
	for _, row := range rows {
		for offset := 0; offset < len(row.values); offset += len(row.columns) {
			effect := journal.Effect{Op: "insert", Table: row.table, PK: map[string]any{}, Values: map[string]any{}}
			for i, column := range row.columns {
				primary := false
				for _, key := range row.primary {
					primary = primary || key == column
				}
				if primary {
					effect.PK[column] = row.values[offset+i]
				} else {
					effect.Values[column] = row.values[offset+i]
				}
			}
			effects = append(effects, effect)
		}
	}
	appendCommandIssueEvent(t, workspace, journal.Event{EventSchema: journal.EventSchemaV1, EventType: "issue.read-fixture", Actor: journal.Actor{Role: "developer"}, Command: journal.Command{Argv: []string{"fid", "test"}, CWD: ".", FIDVersion: "test"}, Effects: effects})
	if _, err := journal.EnsureProjectionFresh(workspace, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
	for id, status := range map[string]string{"FID-task02": "in_progress", "FID-task03": "done", "FID-task04": "done"} {
		setIssueStatus(t, workspace, id, status)
	}
}

func commandIssueListIDs(rows []any) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		item, ok := row.(map[string]any)
		if !ok {
			return nil
		}
		id, _ := item["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

func equalIssueIDs(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
