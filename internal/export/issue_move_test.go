package export

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/issues"
	"github.com/mbell-nzl/fid/internal/journal"
)

func moveExportFixture(t *testing.T) (exportSourceFixture, string, string) {
	t.Helper()
	var task, target string
	fixture := newExportSourceFixture(t, func(t *testing.T, root string) string {
		t.Helper()
		create := func(kind, parent, scheduling string) string {
			t.Helper()
			var p *string
			if parent != "" {
				p = &parent
			}
			r, err := issues.Create(issues.CreateOptions{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), Kind: kind, ParentID: p, Scheduling: scheduling, Title: kind, Actor: "agent:builder", IdempotencyKey: kind + parent + scheduling})
			if err != nil {
				t.Fatal(err)
			}
			return r.ID
		}
		source := create("epic", "", "prioritised")
		target = create("epic", "", "sequential")
		task = create("task", source, "")
		n := 4
		if _, err := issues.Move(issues.MoveOptions{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), TaskID: task, EpicID: target, Actor: "human:mark", Reason: "Split backlog", Sequence: &n, IdempotencyKey: "move"}); err != nil {
			t.Fatal(err)
		}
		return task
	})
	return fixture, task, target
}

func TestIssueMoveExportRoundTrip(t *testing.T) {
	t.Parallel()
	fixture, task, target := moveExportFixture(t)
	root := gittest.ResolvedPath(t, gittest.NewWorkspace(t))
	if _, err := Import(ImportOptions{ArchivePath: fixture.archive, RepositoryRoot: root, MigrationsFS: testMigrationsFS(t), IdempotencyKey: "import"}); err != nil {
		t.Fatal(err)
	}
	assertImportedJournalEquals(t, fixture.workspace, root)
	got, err := issues.Get(issues.GetOptions{WorkspaceRoot: root, MigrationsFS: testMigrationsFS(t), ID: task})
	if err != nil || got.ParentID == nil || *got.ParentID != target || got.Sequence == nil || *got.Sequence != 4 {
		t.Fatalf("imported=%+v,%v", got, err)
	}
	second := filepath.Join(t.TempDir(), "again.zip")
	if _, err := Create(CreateOptions{WorkspaceRoot: root, ArchivePath: second}); err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(ValidateOptions{ArchivePath: second, MigrationsFS: testMigrationsFS(t)}); err != nil {
		t.Fatal(err)
	}
}

func TestIssueMoveAdmission(t *testing.T) {
	t.Parallel()
	fixture, _, _ := moveExportFixture(t)
	lines := leanJournalLines(t, fixture.workspace)
	prefix := lines[:len(lines)-1]
	for _, tc := range []struct {
		name   string
		change func(*journal.Event)
	}{
		{"control", func(*journal.Event) {}},
		{"generic update parent", func(e *journal.Event) {
			e.EventType = "issue.updated"
			e.CommandName = "issue.update"
			e.Effects = e.Effects[:3]
			e.Idempotency = nil
		}},
		{"legacy move", func(e *journal.Event) { e.EventSchema = 1 }},
		{"builder", func(e *journal.Event) { e.ActorV2.ActorType = "agent"; e.ActorV2.ActorID = "builder" }},
		{"orchestrator without policy", func(e *journal.Event) { e.ActorV2.ActorType = "agent"; e.ActorV2.ActorID = "orchestrator" }},
		{"service", func(e *journal.Event) { e.ActorV2.ActorType = "service" }},
		{"wrong command", func(e *journal.Event) { e.CommandName = "issue.update" }},
		{"wrong parent", func(e *journal.Event) { e.Effects[0].Values["parent_id"] = "FID-missing" }},
		{"wrong sequence", func(e *journal.Event) { e.Effects[0].Values["sequence"] = 5 }},
		{"wrong prior", func(e *journal.Event) { e.Effects[0].Prior["parent_id"] = "FID-wrong" }},
		{"wrong guard", func(e *journal.Event) { delete(e.Effects[0].Preconditions, "parent_id") }},
		{"wrong revision", func(e *journal.Event) { e.Effects[1].Values["revision"] = 8 }},
		{"activity subject", func(e *journal.Event) { e.Effects[2].Values["ref_id"] = "FID-wrong" }},
		{"activity actor", func(e *journal.Event) { e.Effects[2].Values["actor"] = "human:other" }},
		{"activity epics", func(e *journal.Event) { moveRecordField(t, e, "from_epic", "FID-wrong") }},
		{"activity reason", func(e *journal.Event) { moveRecordField(t, e, "reason", "  ") }},
		{"retry task", func(e *journal.Event) {
			var r map[string]any
			_ = json.Unmarshal([]byte(e.Effects[3].Values["result_json"].(string)), &r)
			r["task_id"] = "FID-wrong"
			raw, _ := json.Marshal(r)
			e.Effects[3].Values["result_json"] = string(raw)
		}},
		{"retry timestamp", func(e *journal.Event) {
			var r map[string]any
			_ = json.Unmarshal([]byte(e.Effects[3].Values["result_json"].(string)), &r)
			r["event_occurred_at"] = "2026-01-01T00:00:00Z"
			raw, _ := json.Marshal(r)
			e.Effects[3].Values["result_json"] = string(raw)
		}},
		{"extra update", func(e *journal.Event) { e.Effects = append(e.Effects[:1], e.Effects...) }},
		{"extra activity", func(e *journal.Event) { e.Effects = append(e.Effects[:3], e.Effects[2:]...) }},
	} {
		for _, mode := range []string{"live", "replay", "import"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				t.Parallel()
				v, err := newSemanticValidator(testMigrationsFS(t), fiddb.ActiveMigrationVersion)
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := v.close(); err != nil {
						t.Error(err)
					}
				}()
				for _, raw := range prefix {
					var e journal.Event
					if err := json.Unmarshal(raw, &e); err != nil {
						t.Fatal(err)
					}
					if err := applyLeanEmptyEvent(v, mode, e); err != nil {
						t.Fatal(err)
					}
				}
				var event journal.Event
				if err := json.Unmarshal(lines[len(lines)-1], &event); err != nil {
					t.Fatal(err)
				}
				tc.change(&event)
				before := handoffProjectionSnapshot(t, v)
				if mode == "live" {
					err = journal.DryRunProjectEvent(v.conn, event)
				} else {
					err = applyLeanEmptyEvent(v, mode, event)
				}
				if tc.name == "control" {
					if err != nil {
						t.Fatal(err)
					}
					return
				}
				if err == nil {
					t.Fatal("forged move admitted")
				}
				if before != handoffProjectionSnapshot(t, v) {
					t.Fatal("refusal changed projection")
				}
			})
		}
	}
	// Every event admitted by import includes the same recorded policy and move.
	if !strings.Contains(string(lines[len(lines)-1]), "issue.moved") {
		t.Fatal("fixture lacks move")
	}
}

func moveDetails(t *testing.T, e *journal.Event) map[string]any {
	t.Helper()
	m, ok := e.Effects[2].Values["details"].(map[string]any)
	if !ok {
		t.Fatalf("details=%T", e.Effects[2].Values["details"])
	}
	return m
}

// Keep duplicated records consistent to exercise the semantic rule rather
// than merely the retry/activity equality check.
func moveRecordField(t *testing.T, e *journal.Event, field string, value any) {
	t.Helper()
	moveDetails(t, e)[field] = value
	var result map[string]any
	if err := json.Unmarshal([]byte(e.Effects[3].Values["result_json"].(string)), &result); err != nil {
		t.Fatal(err)
	}
	result[field] = value
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	e.Effects[3].Values["result_json"] = string(raw)
}
