package status

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/display"
)

func pendingPostDB(t *testing.T, rounds int) (*sql.DB, []string) {
	t.Helper()
	conn, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "projection.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	for _, statement := range []string{
		`CREATE TABLE review_rounds(id TEXT PRIMARY KEY,record_json TEXT)`,
		`CREATE TABLE review_posts(id TEXT PRIMARY KEY)`,
		`CREATE TABLE round_findings(id TEXT PRIMARY KEY,round_id TEXT)`,
		`CREATE TABLE finding_responses(id TEXT PRIMARY KEY,finding_id TEXT)`,
		`CREATE TABLE merge_calls(handoff_id TEXT,verdict TEXT,actor TEXT,reason TEXT,source_id TEXT,at TEXT)`,
		`CREATE TABLE handoffs(id TEXT PRIMARY KEY,task_id TEXT,record_json TEXT)`,
	} {
		mergedExec(t, conn, statement)
	}
	ids := []string{}
	for i := range rounds {
		// IDs run opposite to recording order; all rounds share a timestamp.
		id := fmt.Sprintf("RND-%06x", 0xffffff-i)
		ids = append(ids, id)
		mergedExec(t, conn, `INSERT INTO review_rounds VALUES(?,?)`, id, `{"stream":"primary","at":"2026-11-24T00:00:00Z"}`)
	}
	return conn, ids
}

func TestPendingReviewPostWarnings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		rounds   int
		postOld  bool
		response bool
		sealed   bool
		runJudge bool
	}{
		{name: "none"},
		{name: "single", rounds: 1},
		{name: "multiple", rounds: 2},
		{name: "backlog", rounds: 65},
		{name: "all posted", rounds: 1, postOld: true},
		{name: "oldest posted", rounds: 3, postOld: true},
		{name: "pending response only", rounds: 2, postOld: true, response: true},
		{name: "round and response count once", rounds: 2, response: true},
		{name: "sealed oldest excluded", rounds: 3, sealed: true},
		{name: "run judge pending immediately", rounds: 3, runJudge: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			conn, ids := pendingPostDB(t, tc.rounds)
			want := map[string][]string{}
			for _, id := range ids {
				want[id] = []string{id}
			}
			if tc.postOld {
				mergedExec(t, conn, `INSERT INTO review_posts VALUES(?)`, ids[0])
				delete(want, ids[0])
			}
			if tc.response {
				mergedExec(t, conn, `INSERT INTO round_findings VALUES('FND-aaaaaa',?)`, ids[0])
				for _, id := range []string{"FRS-aaaaaa", "FRS-bbbbbb"} {
					mergedExec(t, conn, `INSERT INTO finding_responses VALUES(?,'FND-aaaaaa')`, id)
					want[ids[0]] = append(want[ids[0]], id)
				}
			}
			if tc.sealed || tc.runJudge {
				mergedExec(t, conn, `INSERT INTO handoffs VALUES(?,?,?)`, "HOF-aaaaaa", "FID-aaaaaa", `{}`)
				mergedExec(t, conn, `UPDATE review_rounds SET record_json='{"stream":"judge","handoff_id":"HOF-aaaaaa","task_id":"FID-aaaaaa"}' WHERE id=?`, ids[0])
				if tc.sealed {
					delete(want, ids[0])
				} else {
					mergedExec(t, conn, `UPDATE handoffs SET record_json='{"target":{"run_id":"EPR-aaaaaa","branch":"epic/FID-aaaaaa"}}' WHERE id='HOF-aaaaaa'`)
				}
			}
			result := Result{GeneratedAt: testAt, Backup: Backup{State: "needs-you"}, Warnings: []Warning{
				NewWarning("policy-unavailable", "Policy unavailable", "fix policy", nil),
			}}
			if err := result.readPendingPosts(conn); err != nil {
				t.Fatal(err)
			}
			result.Warnings = append(result.Warnings, NewWarning("review-unavailable", "Review unavailable", "fix review", nil))
			before := mergedJSON(t, result.Fields()["warnings"])
			for _, all := range []bool{false, true} {
				text := writeText(t, result, display.Renderer{}, all)
				count := 0
				if len(want) > 0 {
					count = 1
					noun := "reviews"
					if len(want) == 1 {
						noun = "review"
					}
					oldest := ids[0]
					if tc.sealed || tc.postOld && !tc.response {
						oldest = ids[1]
					}
					warning := fmt.Sprintf("  ⚠ PR comments pending for %d %s\n      → fid review post %s\n", len(want), noun, oldest)
					if !strings.Contains(text, warning) {
						t.Errorf("all=%v: want %q in:\n%s", all, warning, text)
					}
				}
				if strings.Count(text, "PR comments pending") != count || strings.Count(text, "fid review post") != count {
					t.Errorf("all=%v: want %d pending warning:\n%s", all, count, text)
				}
				if !strings.Contains(text, "Policy unavailable\n      → fix policy") || !strings.Contains(text, "Review unavailable\n      → fix review") {
					t.Errorf("other warnings lost:\n%s", text)
				}
			}
			if after := mergedJSON(t, result.Fields()["warnings"]); after != before {
				t.Fatalf("text rendering changed JSON warnings: %s", after)
			}
			var warnings []struct {
				Kind       string   `json:"kind"`
				Summary    string   `json:"summary"`
				NextAction string   `json:"next_action"`
				RoundID    string   `json:"round_id"`
				Pending    []string `json:"pending"`
			}
			if err := json.Unmarshal([]byte(before), &warnings); err != nil {
				t.Fatal(err)
			}
			got := map[string][]string{}
			for _, item := range warnings {
				if item.Kind == "review-post-pending" {
					if _, duplicate := got[item.RoundID]; duplicate || item.Summary != "PR comments pending for review "+item.RoundID || item.NextAction != "fid review post "+item.RoundID {
						t.Errorf("unexpected round warning: %s", before)
					}
					got[item.RoundID] = item.Pending
				}
			}
			for _, pending := range want {
				slices.Sort(pending)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("JSON pending rounds = %v, want %v", got, want)
			}
		})
	}
}
