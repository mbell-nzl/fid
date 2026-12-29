package status

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/usagerecord"
)

func mergedDB(t *testing.T) *sql.DB {
	t.Helper()
	q, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "projection.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })
	for _, statement := range []string{
		`CREATE TABLE issues(id TEXT, title TEXT, kind TEXT, status TEXT, summary TEXT)`,
		`CREATE TABLE handoffs(id TEXT,task_id TEXT,record_json TEXT)`,
		`CREATE TABLE merge_observations(id TEXT,task_id TEXT,handoff_id TEXT,record_json TEXT)`,
		`CREATE TABLE merge_holds(task_id TEXT,handoff_id TEXT,at TEXT)`,
		`CREATE TABLE review_rounds(task_id TEXT,record_json TEXT)`,
		`CREATE TABLE merge_calls(handoff_id TEXT,verdict TEXT,actor TEXT,reason TEXT,source_id TEXT,at TEXT)`,
		`CREATE TABLE usage_sessions(task_id TEXT,record_json TEXT)`,
		`CREATE TABLE ci_results(task_id TEXT,merge_id TEXT,record_json TEXT)`,
		`CREATE TABLE ci_rework_returns(task_id TEXT)`,
		`CREATE TABLE completions(task_id TEXT,record_json TEXT)`,
		`CREATE TABLE person_decisions(id TEXT,kind TEXT,subject_id TEXT,actor TEXT,reason TEXT,decided_at TEXT,binding_json TEXT)`,
	} {
		mergedExec(t, q, statement)
	}
	return q
}
func mergedExec(t *testing.T, q *sql.DB, statement string, args ...any) {
	t.Helper()
	if _, err := q.Exec(statement, args...); err != nil {
		t.Fatal(err)
	}
}
func mergedJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func seedMerged(t *testing.T, q *sql.DB, id, kind, state string, at time.Time) {
	t.Helper()
	mergedExec(t, q, `INSERT INTO issues(id, title, kind, status) VALUES(?,?,?,?)`, id, "Title of "+id, kind, state)
	h := handoffrecord.Record{View: handoffrecord.View{ID: "H-" + id}, TaskID: id, Lane: "standard"}
	mergedExec(t, q, `INSERT INTO handoffs VALUES(?,?,?)`, h.ID, id, mergedJSON(t, h))
	m := mergerecord.Merge{ID: "M-" + id, TaskID: id, HandoffID: h.ID, Number: 63, PR: "https://github.com/mbell-nzl/fid/pull/63", Repository: "mbell-nzl/fid", BaseBranch: "trunk", MergeCommit: strings.Repeat("a", 40), HeadSHA: strings.Repeat("b", 40), HeadTree: strings.Repeat("c", 40), MergedAt: at.UTC().Format(time.RFC3339), ObservedAt: at.UTC().Format(time.RFC3339)}
	mergedExec(t, q, `INSERT INTO merge_observations VALUES(?,?,?,?)`, m.ID, id, h.ID, mergedJSON(t, m))
}
func TestMergedDigest(t *testing.T) {
	t.Parallel()
	q := mergedDB(t)
	now := time.Date(2026, 11, 30, 16, 0, 0, 0, nzdt)
	for _, tc := range []struct {
		id, kind, state string
		ago             time.Duration
	}{
		{"FID-old", "task", "done", 25 * time.Hour},
		{"FID-held", "task", "done", 4 * time.Hour},
		{"FID-new", "task", "in_review", time.Hour},
		{"FID-sealed", "task", "done", 2 * time.Hour},
		{"FID-sub", "subtask", "done", time.Hour},
		{"FID-held2", "task", "done", 3 * time.Hour},
		{"FID-future", "task", "done", -time.Hour},
	} {
		seedMerged(t, q, tc.id, tc.kind, tc.state, now.Add(-tc.ago))
	}
	// Count holds across hand-offs, excluding a hold recorded after the merge.
	for _, h := range []struct {
		task, handoff string
		ago           time.Duration
	}{
		{"FID-held", "older-handoff", 6 * time.Hour}, {"FID-held", "H-FID-held", 5 * time.Hour},
		{"FID-new", "H-FID-new", 0}, {"FID-held2", "H-FID-held2", 4 * time.Hour},
	} {
		mergedExec(t, q, `INSERT INTO merge_holds VALUES(?,?,?)`, h.task, h.handoff, now.Add(-h.ago).UTC().Format(time.RFC3339))
	}
	for _, r := range []reviewrecord.Round{
		{ID: "judge-old", TaskID: "FID-held", HandoffID: "older-handoff", Stream: "judge", Verdict: "HOLD", Binding: reviewrecord.Binding{Algorithm: "recorded", Fingerprint: "stale"}},
		{ID: "judge", TaskID: "FID-held", HandoffID: "H-FID-held", Stream: "judge", Verdict: "MERGE"},
		{ID: "secret", TaskID: "FID-sealed", HandoffID: "H-FID-sealed", Stream: "judge", Verdict: "SECRET CALL", Reason: "secret reason"},
		{TaskID: "FID-held", Stream: "primary", Verdict: "CHANGES"},
		{TaskID: "FID-held", Stream: "separate", Verdict: "CHANGES"},
	} {
		mergedExec(t, q, `INSERT INTO review_rounds VALUES(?,?)`, r.TaskID, mergedJSON(t, r))
	}
	mergedExec(t, q, `INSERT INTO ci_rework_returns VALUES(?)`, "FID-held")
	// Later task history must not replace the lane or judge of the merged hand-off.
	laterHandoff := handoffrecord.Record{View: handoffrecord.View{ID: "H-later"}, TaskID: "FID-held", Lane: "routine"}
	mergedExec(t, q, `INSERT INTO handoffs VALUES(?,?,?)`, laterHandoff.ID, laterHandoff.TaskID, mergedJSON(t, laterHandoff))
	mergedExec(t, q, `INSERT INTO merge_calls VALUES(?,?,?,?,?,?)`, "H-FID-held", "HOLD", "human:mark", "Wait", "call", now.Add(-5*time.Hour).UTC().Format(time.RFC3339))
	parsed, err := usagerecord.Parse("codex", []byte(`{"type":"turn.completed","usage":{"input_tokens":82500000,"output_tokens":0,"cached_input_tokens":0,"cache_write_input_tokens":0,"reasoning_output_tokens":0}}`), "")
	if err != nil {
		t.Fatal(err)
	}
	usage := usagerecord.Record{ID: "U-1", TaskID: "FID-held", HoldID: "hold", Actor: "agent:builder", Role: "build", RecordedAt: now.UTC().Format(time.RFC3339), Parsed: parsed}
	mergedExec(t, q, `INSERT INTO usage_sessions VALUES(?,?)`, usage.TaskID, mergedJSON(t, usage))
	r := Result{GeneratedAt: now, Backup: Backup{State: "needs-you"}, NeedsYou: []NeedsYouItem{{Summary: "A decision"}}}
	if err := r.readMerged(q, Options{Now: now}); err != nil {
		t.Fatal(err)
	}
	raw := mergedJSON(t, r.Fields()["merged"])
	var entries []map[string]any
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		t.Fatal(err)
	}
	want := []string{"FID-held2", "FID-held", "FID-new", "FID-sealed"}
	if len(entries) != len(want) {
		t.Fatalf("merged: %s", raw)
	}
	for i, id := range want {
		if entries[i]["id"] != id {
			t.Fatalf("order: %s", raw)
		}
	}
	held := entries[1]
	for key, want := range map[string]any{"lane": "standard", "pr_number": float64(63), "pr_url": "https://github.com/mbell-nzl/fid/pull/63", "hold_count": float64(2), "rework_count": float64(3), "tokens": float64(82500000), "judge_call": "MERGE", "judge_agrees": false, "done": true, "done_state": "done"} {
		if held[key] != want {
			t.Errorf("%s=%v want %v", key, held[key], want)
		}
	}
	if entries[2]["done_state"] != "merged manually, waiting for CI" || entries[2]["done"] != false || entries[2]["tokens"] != nil || entries[2]["judge_call"] != nil || entries[3]["judge_call"] != nil || strings.Contains(raw, "SECRET") || strings.Contains(raw, "secret reason") {
		t.Fatalf("unknown or sealed facts: %s", raw)
	}
	text := writeText(t, r, display.Renderer{}, false)
	if strings.Contains(text, "SECRET") || strings.Contains(text, "secret reason") {
		t.Fatalf("sealed judge leaked: %s", text)
	}
	details := strings.Join(strings.Fields(text), " ")
	if !strings.Contains(details, "MERGED last 24 hours") || !strings.Contains(details, "no judge") || !strings.Contains(details, "judge sealed") || !strings.Contains(details, "judge MERGE, disagrees") || !strings.Contains(details, "held once") || !strings.Contains(details, "held 2 times") || !strings.Contains(details, "3 reworks") || !strings.Contains(details, "82.5M tokens") {
		t.Fatalf("digest text: %s", text)
	}
	assertRowsFitTheBox(t, text)
	golden, err := os.ReadFile("testdata/merged.txt")
	if err != nil {
		t.Fatal(err)
	}
	if text != string(golden) {
		t.Fatalf("digest golden differs:\n%s", text)
	}
	since := "1h"
	later := Result{GeneratedAt: now, Backup: Backup{State: "needs-you"}}
	if err := later.readMerged(q, Options{Now: now, Since: &since}); err != nil {
		t.Fatal(err)
	}
	if len(later.Merged) != 1 || later.Merged[0].ID != "FID-new" {
		t.Fatalf("inclusive lower boundary: %+v", later.Merged)
	}
	if text := writeText(t, later, display.Renderer{}, false); !strings.Contains(text, "MERGED  since 2026-11-30 15:00") {
		t.Fatalf("duration header: %s", text)
	}
	since = "2026-11-30"
	if err := later.readMerged(q, Options{Now: now, Since: &since}); err != nil {
		t.Fatal(err)
	}
	if text := writeText(t, later, display.Renderer{}, false); !strings.Contains(text, "MERGED  since 2026-11-30\n") {
		t.Fatalf("date header: %s", text)
	}
	since = "0h"
	if err := later.readMerged(q, Options{Now: now, Since: &since}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(writeText(t, later, display.Renderer{}, false), "MERGED") {
		t.Fatal("empty merged section shown")
	}
}

func TestMergedTitleEscaping(t *testing.T) {
	t.Parallel()
	q := mergedDB(t)
	seedMerged(t, q, "FID-x", "task", "done", testAt)
	mergedExec(t, q, `UPDATE issues SET title=?`, "T"+controls)
	r := Result{GeneratedAt: testAt, Backup: Backup{State: "needs-you"}}
	if err := r.readMerged(q, Options{Now: testAt}); err != nil {
		t.Fatal(err)
	}
	text := writeText(t, r, display.Renderer{}, false)
	assertNoRawControls(t, text)
	if !strings.Contains(text, "T"+escapedControls) {
		t.Fatalf("title: %s", text)
	}
	if r.Merged[0].Title != "T"+controls {
		t.Fatal("JSON title changed")
	}
}

func TestMergedDetailVariants(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		tokens int64
		want   string
	}{
		{0, "0 tokens"}, {999, "999 tokens"}, {950000, "950K tokens"}, {129000000, "129.0M tokens"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			t.Parallel()
			q := mergedDB(t)
			seedMerged(t, q, "FID-x", "task", "done", testAt)
			r := reviewrecord.Round{ID: "judge", TaskID: "FID-x", HandoffID: "H-FID-x", Stream: "judge", Verdict: "MERGE"}
			mergedExec(t, q, `INSERT INTO review_rounds VALUES(?,?)`, r.TaskID, mergedJSON(t, r))
			r = reviewrecord.Round{TaskID: "FID-x", Stream: "primary", Verdict: "CHANGES"}
			mergedExec(t, q, `INSERT INTO review_rounds VALUES(?,?)`, r.TaskID, mergedJSON(t, r))
			mergedExec(t, q, `INSERT INTO merge_calls VALUES(?,?,?,?,?,?)`, "H-FID-x", "MERGE", "human:mark", "Observed merge", "call", testAt.UTC().Format(time.RFC3339))
			// Two independently recorded sessions must both contribute to the total.
			for i := range 2 {
				n := tc.tokens / 2
				if i == 1 {
					n = tc.tokens - n
				}
				payload := `{"type":"turn.completed","usage":{"input_tokens":` + mergedJSON(t, n) + `,"output_tokens":0,"cached_input_tokens":0,"cache_write_input_tokens":0,"reasoning_output_tokens":0}}`
				parsed, err := usagerecord.Parse("codex", []byte(payload), "")
				if err != nil {
					t.Fatal(err)
				}
				u := usagerecord.Record{ID: "usage", TaskID: "FID-x", HoldID: "hold", Actor: "agent:builder", Role: "build", RecordedAt: testAt.UTC().Format(time.RFC3339), Parsed: parsed}
				mergedExec(t, q, `INSERT INTO usage_sessions VALUES(?,?)`, u.TaskID, mergedJSON(t, u))
			}
			result := Result{GeneratedAt: testAt, Backup: Backup{State: "needs-you"}}
			if err := result.readMerged(q, Options{Now: testAt}); err != nil {
				t.Fatal(err)
			}
			text := strings.Join(strings.Fields(writeText(t, result, display.Renderer{}, false)), " ")
			for _, want := range []string{"judge MERGE, agrees", "1 rework", tc.want} {
				if !strings.Contains(text, want) {
					t.Fatalf("missing %s: %s", want, text)
				}
			}
			if strings.Contains(text, "held") || strings.Contains(text, "1 reworks") {
				t.Fatalf("zero or singular detail: %s", text)
			}
		})
	}
}
