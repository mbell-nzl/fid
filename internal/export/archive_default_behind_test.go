package export

import (
	"encoding/json"
	"testing"

	"github.com/mbell-nzl/fid/internal/defaultconflict"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func defaultBehindArchiveFixture(t *testing.T) (*semanticValidator, journal.Event) {
	t.Helper()
	v, e := defaultConflictArchiveFixture(t)
	if err := migrateSemanticProjection(v.conn, testMigrationsFS(t), 49); err != nil {
		t.Fatal(err)
	}
	var err error
	v.tables, err = loadSemanticTables(v.conn)
	if err != nil {
		t.Fatal(err)
	}
	v.profile = 49
	var r defaultconflict.Record
	if err := json.Unmarshal([]byte(e.Effects[0].Values["record_json"].(string)), &r); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := v.conn.QueryRow(`SELECT effective_json FROM policy_snapshots WHERE sequence=1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var p policy.Effective
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	lane := p.Lanes["standard"]
	lane.AutoMerge = true
	p.Lanes["standard"], p.RequiredGitHubChecks = lane, []string{"quality"}
	r.Cause, r.ConflictingPaths, r.Policy = "default-behind", []string{}, &p
	e.Effects[0].Values["record_json"] = encodedLean(r)
	judge := reviewrecord.Round{ID: "RND-judge", TaskID: "FID-a", HandoffID: r.HandoffID, Stream: "judge", Verdict: "MERGE", Binding: reviewrecord.Bind(r.Binding)}
	if _, err := v.conn.Exec(`INSERT INTO review_rounds VALUES(?,?,?,?)`, judge.ID, judge.TaskID, judge.HandoffID, encodedLean(judge)); err != nil {
		t.Fatal(err)
	}
	return v, e
}

func TestDefaultBehindAdmissionEveryPath(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"live", "replay", "import"} {
		for _, tc := range []struct {
			name   string
			change func(*defaultconflict.Record)
			sql    string
			valid  bool
		}{
			{name: "complete without git objects", valid: true},
			{name: "missing policy", change: func(r *defaultconflict.Record) { r.Policy = nil }},
			{name: "disabled delegation", change: func(r *defaultconflict.Record) {
				lane := r.Policy.Lanes["standard"]
				lane.AutoMerge = false
				r.Policy.Lanes["standard"] = lane
			}},
			{name: "checks missing", change: func(r *defaultconflict.Record) { r.Policy.RequiredGitHubChecks = []string{} }},
			{name: "base current", change: func(r *defaultconflict.Record) { r.DefaultCommit = r.Binding.Base }},
			{name: "paths present", change: func(r *defaultconflict.Record) { r.ConflictingPaths = []string{"notes.md"} }},
			{name: "paths absent", change: func(r *defaultconflict.Record) { r.ConflictingPaths = nil }},
			{name: "stale fingerprint", change: func(r *defaultconflict.Record) { r.Binding.Fingerprint = r.DefaultCommit + r.DefaultCommit[:24] }},
			{name: "judge missing", sql: `DELETE FROM review_rounds WHERE id='RND-judge'`},
			{name: "judge holds", sql: `UPDATE review_rounds SET record_json=json_set(record_json,'$.verdict','HOLD') WHERE id='RND-judge'`},
			{name: "merge held", sql: `INSERT INTO merge_holds VALUES('PDN-hold','FID-a','HOF-100001','human:mark','Wait','2026-11-10T09:07:00Z')`},
			{name: "lane changed", sql: `UPDATE issues SET lane='assured' WHERE id='FID-a'`},
			{name: "reservation released", sql: `UPDATE holds SET kept=0`},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				v, e := defaultBehindArchiveFixture(t)
				if tc.sql != "" {
					if _, err := v.conn.Exec(tc.sql); err != nil {
						t.Fatal(err)
					}
				}
				if tc.change != nil {
					var r defaultconflict.Record
					if err := json.Unmarshal([]byte(e.Effects[0].Values["record_json"].(string)), &r); err != nil {
						t.Fatal(err)
					}
					tc.change(&r)
					e.Effects[0].Values["record_json"] = encodedLean(r)
				}
				before := handoffProjectionSnapshot(t, v)
				err := applyReworkEvent(v, mode, e)
				if (err == nil) != tc.valid {
					t.Fatalf("admission=%v, want valid=%t", err, tc.valid)
				}
				if !tc.valid && handoffProjectionSnapshot(t, v) != before {
					t.Fatal("refusal changed the projection")
				}
			})
		}
	}
}
