package usagereport

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/usagerecord"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestReportCompletionFilters(t *testing.T) {
	t.Parallel()
	conn := reportDatabase(t)
	for _, row := range []struct{ id, status, at, epic string }{
		{"before", "done", "2026-11-27T00:59:59+01:00", "epic"},
		{"first", "done", "2026-11-27T01:00:00+01:00", "epic"},
		{"last", "done", "2026-12-14T00:59:59.999+01:00", "epic"},
		{"after", "done", "2026-12-14T00:00:00Z", "epic"},
		{"other", "done", "2026-12-01T00:00:00Z", "other-epic"},
		{"active", "in_progress", "2026-12-01T00:00:00Z", "epic"},
		{"cancelled", "cancelled", "2026-12-01T00:00:00Z", "epic"},
		{"no-receipt", "done", "", "epic"},
		{"no-usage", "done", "2026-12-01T00:00:00Z", "epic"},
	} {
		seedTask(t, conn, row.id, "standard", row.status, row.at, row.epic)
		if row.id != "no-usage" {
			seedUsage(t, conn, row.id, "build", "", "codex", "model", codexReport(100, 40, 7, 20))
		}
	}
	for _, tc := range []struct {
		name    string
		filters Filters
		want    []string
	}{
		{"inclusive UTC dates", Filters{Since: "2026-11-27", Until: "2026-12-13", Epic: "epic"}, []string{"first", "last"}},
		{"all epics", Filters{Since: "2026-11-27", Until: "2026-12-13"}, []string{"first", "other", "last"}},
		{"one day", Filters{Since: "2026-12-01", Until: "2026-12-01"}, []string{"other"}},
		{"since only", Filters{Since: "2026-12-13"}, []string{"last", "after"}},
		{"until only", Filters{Until: "2026-11-27"}, []string{"before", "first"}},
		{"no filters", Filters{}, []string{"before", "first", "other", "last", "after"}},
		{"no matches", Filters{Epic: "missing"}, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readProjection(conn, tc.filters)
			if err != nil {
				t.Fatal(err)
			}
			ids := []string{}
			for _, task := range got.Tasks {
				ids = append(ids, task.ID)
			}
			if !reflect.DeepEqual(ids, tc.want) {
				t.Fatalf("tasks = %v, want %v", ids, tc.want)
			}
			if got.Summary.All.Tasks != len(tc.want) {
				t.Fatalf("summary = %+v", got.Summary)
			}
			if got.Tasks == nil || got.Summary.ByLane == nil {
				t.Fatal("nil collections")
			}
		})
	}
}

func TestReportSplitsAndMedians(t *testing.T) {
	t.Parallel()
	conn := reportDatabase(t)
	seedTask(t, conn, "a", "standard", "done", "2026-12-01T00:00:00Z", "")
	seedTask(t, conn, "b", "standard", "done", "2026-12-01T00:00:00Z", "")
	seedTask(t, conn, "c", "assured", "done", "2026-12-01T00:00:00Z", "")
	seedUsage(t, conn, "a", "build", "", "codex", "hold/model", codexReport(100, 40, 7, 20))
	seedUsage(t, conn, "a", "fix", "", "claude", "hold/model", `{"type":"result","modelUsage":{"small":{"inputTokens":1,"cacheReadInputTokens":10,"cacheCreationInputTokens":2,"outputTokens":3},"large":{"inputTokens":4,"cacheReadInputTokens":20,"cacheCreationInputTokens":5,"outputTokens":6}}}`)
	seedUsage(t, conn, "a", "review", "primary", "codex", "", codexReport(10, 5, 0, 2))
	seedUsage(t, conn, "a", "review", "separate", "codex", "hold/model", codexReport(20, 10, 0, 3))
	seedUsage(t, conn, "a", "judge", "judge", "codex", "judge/model", codexReport(30, 20, 0, 4))
	seedUsage(t, conn, "b", "build", "", "codex", "hold/model", codexReport(0, 0, 0, 0))
	seedUsage(t, conn, "c", "build", "", "codex", "hold/model", codexReport(1000, 900, 0, 1))
	got, err := readProjection(conn, Filters{})
	if err != nil {
		t.Fatal(err)
	}
	a := got.Tasks[0]
	if a.Sessions != 5 || a.Tokens != (Tokens{Fresh: 128, CacheRead: 105, Total: 247}) {
		t.Fatalf("task = %+v", a)
	}
	if a.ByRole["review.primary"].Fresh != 7 || a.ByRole["review.separate"].Total != 23 || a.ByRole["judge.judge"].Total != 34 {
		t.Fatalf("roles = %+v", a.ByRole)
	}
	if a.ByModel["small"].Tokens != (Tokens{Fresh: 4, CacheRead: 10, Total: 16}) || a.ByModel["large"].Fresh != 10 || a.ByModel[""].Total != 12 {
		t.Fatalf("models = %+v", a.ByModel)
	}
	if a.ByTool["codex"].Total != 196 || a.ByTool["claude"].Total != 51 {
		t.Fatalf("tools = %+v", a.ByTool)
	}
	if a.ByRole["build"].Sessions != 1 || a.ByModel["hold/model"].Sessions != 2 || a.ByTool["codex"].Sessions != 4 {
		t.Fatalf("session splits = %+v", a)
	}
	for _, groups := range []map[string]Usage{a.ByRole, a.ByModel, a.ByTool} {
		sum := Tokens{}
		for _, counts := range groups {
			sum.Fresh += counts.Fresh
			sum.CacheRead += counts.CacheRead
			sum.Total += counts.Total
		}
		if sum != a.Tokens {
			t.Fatalf("split sum = %+v, want %+v", sum, a.Tokens)
		}
	}
	if got.Summary.ByLane["standard"].Tasks != 2 || string(*got.Summary.ByLane["standard"].MedianFresh) != "64" || string(*got.Summary.ByLane["standard"].MedianTotal) != "123.5" {
		t.Fatalf("standard = %+v", got.Summary.ByLane["standard"])
	}
	if got.Summary.All.Tasks != 3 || string(*got.Summary.All.MedianFresh) != "101" || string(*got.Summary.All.MedianTotal) != "247" {
		t.Fatalf("all = %+v", got.Summary.All)
	}
}

func TestReportEmptyAndLargeCounts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		counts  []int64
		want    string
		wantErr bool
	}{
		{"empty", nil, "", false},
		{"exact beyond float", []int64{9007199254740993}, "9007199254740993", false},
		{"even near limit", []int64{math.MaxInt64 - 1, math.MaxInt64}, "9223372036854775806.5", false},
		{"task overflow", []int64{math.MaxInt64, 1}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := reportDatabase(t)
			for i, count := range tc.counts {
				id := fmt.Sprint(i)
				if tc.wantErr {
					id = "same"
				}
				seedTask(t, conn, id, "routine", "done", "2026-12-01T00:00:00Z", "")
				seedUsage(t, conn, id, "build", "", "codex", "m", codexReport(count, 0, 0, 0))
			}
			got, err := readProjection(conn, Filters{})
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "overflow") {
					t.Fatalf("error = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if got.Summary.All.MedianTotal != nil || got.Summary.All.MedianFresh != nil {
					t.Fatal("empty medians must be null")
				}
			} else {
				encoded, err := json.Marshal(got.Summary.All)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(encoded), `"median_total":`+tc.want+`}`) {
					t.Fatalf("encoded median = %s, want %s", encoded, tc.want)
				}
			}
		})
	}
}

func TestReportRejectsInvalidRetainedRecords(t *testing.T) {
	t.Parallel()
	for _, statement := range []string{
		`UPDATE usage_sessions SET record_json='{'`,
		`UPDATE usage_sessions SET record_json=json_set(record_json,'$.counts.total',1)`,
		`UPDATE usage_sessions SET record_json=json_set(record_json,'$.task_id','other')`,
		`UPDATE completions SET record_json=json_set(record_json,'$.at','invalid')`,
	} {
		t.Run(statement, func(t *testing.T) {
			conn := reportDatabase(t)
			seedTask(t, conn, "task", "standard", "done", "2026-12-01T00:00:00Z", "")
			seedUsage(t, conn, "task", "build", "", "codex", "model", codexReport(100, 40, 7, 20))
			if _, err := conn.Exec(statement); err != nil {
				t.Fatal(err)
			}
			if _, err := readProjection(conn, Filters{}); err == nil {
				t.Fatal("accepted invalid retained record")
			}
		})
	}
}

func TestReportRejectsInvalidDates(t *testing.T) {
	t.Parallel()
	for _, filters := range []Filters{{Since: "2026-02-30"}, {Until: "yesterday"}, {Since: "2026-12-13T00:00:00Z"}, {Since: "2026-12-14", Until: "2026-12-13"}} {
		var input *InputError
		if _, err := Read(Options{Filters: filters}); !errors.As(err, &input) {
			t.Fatalf("filters %+v: error = %v, want a date input error before opening a project", filters, err)
		}
	}
}

func reportDatabase(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "report.sqlite")
	if err := fiddb.MigrateUp(path, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
	// These are reader fixtures in the real schema. Evidence outside the
	// report's inputs is omitted; no journal or production ledger is used.
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func seedTask(t *testing.T, conn *sql.DB, id, lane, status, at, epic string) {
	t.Helper()
	if epic != "" {
		if _, err := conn.Exec(`INSERT OR IGNORE INTO issues(id,kind,title,workflow_id,status) VALUES(?,'epic',?,'epic-default','todo')`, epic, epic); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(`INSERT OR IGNORE INTO epic_metadata(issue_id,scheduling) VALUES(?,'prioritised')`, epic); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.Exec(`INSERT OR IGNORE INTO issues(id,kind,title,workflow_id,status,lane,parent_id) VALUES(?,'task',?,'task-default',?,?,NULLIF(?,''))`, id, id, status, lane, epic); err != nil {
		t.Fatal(err)
	}
	if at != "" {
		raw, _ := json.Marshal(map[string]string{"at": at})
		if _, err := conn.Exec(`INSERT OR IGNORE INTO completions(id,task_id,handoff_id,merge_id,record_json) VALUES(?,?, 'handoff','merge',?)`, id, id, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
}

func seedUsage(t *testing.T, conn *sql.DB, task, role, stream, tool, model, raw string) {
	t.Helper()
	p, err := usagerecord.Parse(tool, []byte(raw), model)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := conn.QueryRow(`SELECT count(*) FROM usage_sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("usage-%d", n)
	r := usagerecord.Record{ID: id, TaskID: task, HoldID: id, Actor: "agent:builder", Model: model, Role: role, Stream: stream, RecordedAt: "2026-12-20T00:00:00Z", Parsed: p}
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(`INSERT INTO usage_sessions VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, id, task, id, r.Actor, model, role, stream, tool, "digest", p.ParserRevision, p.ToolVersion, p.VersionSource, p.Counts.Input, p.Counts.CacheRead, p.Counts.CacheWrite, p.Counts.Output, p.Counts.Reasoning, p.Counts.Total, string(encoded), r.RecordedAt)
	if err != nil {
		t.Fatal(err)
	}
}

func codexReport(input, cached, write, output int64) string {
	return fmt.Sprintf(`{"type":"turn.completed","usage":{"input_tokens":%d,"cached_input_tokens":%d,"cache_write_input_tokens":%d,"output_tokens":%d,"reasoning_output_tokens":0}}`, input, cached, write, output)
}

func TestReportDistinguishesAutomaticMerges(t *testing.T) {
	t.Parallel()
	conn := reportDatabase(t)
	for _, id := range []string{"automatic", "person"} {
		seedTask(t, conn, id, "standard", "done", "2026-12-20T01:00:00Z", "")
		seedUsage(t, conn, id, "build", "", "codex", "model", codexReport(100, 40, 0, 20))
		raw := `{}`
		if id == "automatic" {
			raw = `{"automatic":true}`
		}
		if _, err := conn.Exec(`INSERT INTO merge_observations(id,task_id,handoff_id,merge_commit,record_json) VALUES(?,?,'handoff',?,?)`, id, id, id, raw); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(`UPDATE completions SET merge_id=? WHERE task_id=?`, id, id); err != nil {
			t.Fatal(err)
		}
	}
	result, err := readProjection(conn, Filters{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Tasks) != 2 || !result.Tasks[0].Automatic || result.Tasks[1].Automatic {
		t.Fatalf("tasks=%+v", result.Tasks)
	}
	if result.Summary.All.Tasks != 2 {
		t.Fatalf("summary=%+v", result.Summary)
	}
}
