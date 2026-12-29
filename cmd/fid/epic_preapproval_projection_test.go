//go:build fid_epic_rehearsal

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalIncompleteRecord(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		mutate     func(*epicrun.Record)
	}{
		{"missing snapshot", "no full plan binding", func(r *epicrun.Record) { r.Plan.Snapshot = nil }},
		{"missing documents", "no full plan binding", func(r *epicrun.Record) { r.Plan.Snapshot.Documents = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if r.err != nil {
				t.Fatalf("pre-approve: %#v", r)
			}
			runID := decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)["id"].(string)
			assertPreApprovalPermission(t, f, epic, runID, "current")
			q, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = q.Close() }()
			// Model an incomplete projection inside a rolled-back test
			// transaction. Journal admission rejects these records already.
			tx, err := q.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			record, err := epicrun.Latest(tx, epic)
			if err != nil || record == nil {
				t.Fatalf("run = %+v, %v", record, err)
			}
			tc.mutate(record)
			raw, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec("UPDATE epic_runs SET record_json=? WHERE id=?", string(raw), runID); err != nil {
				t.Fatal(err)
			}
			if _, err := epicrun.RequireCurrent(tx, f.workspace, epic, runID); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("permission with incomplete record: %v", err)
			}
		})
	}
}

func TestPreApprovalRehearsalRestoredCancelledTask(t *testing.T) {
	t.Parallel()
	f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	lifecycleResult(t, f.run("--json", "issue", "transition", task, "--to", "cancelled", "--actor", "human:mark", "--reason", "Cancel task", "--idempotency-key", "cancel-task"), "issue.transition")
	r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if r.err != nil {
		t.Fatalf("pre-approve with cancelled task: %#v", r)
	}
	runID := decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)["id"].(string)
	assertPreApprovalPermission(t, f, epic, runID, "current")
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	tx, err := q.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	// Restoring cancelled work is a later task. Rehearse the planned
	// permission boundary against the restored status, without inventing
	// a journal event or a command for the future feature.
	if _, err := tx.Exec("UPDATE issues SET status='todo' WHERE id=?", task); err != nil {
		t.Fatal(err)
	}
	if _, err := epicrun.RequireCurrent(tx, f.workspace, epic, runID); err == nil || !strings.Contains(err.Error(), task+" no longer cancelled") {
		t.Fatalf("permission after restoring cancelled task: %v", err)
	}
}

func TestPreApprovalRehearsalUnreadableRecord(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"approval", "withdrawal", "non-epic subject", "earlier version"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			f, epic, task := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
			r := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
			if r.err != nil {
				t.Fatalf("pre-approve: %#v", r)
			}
			runID := decodeCanonicalResult(t, r.stdout)["run"].(map[string]any)["id"].(string)
			assertPreApprovalPermission(t, f, epic, runID, "current")
			probe := "UPDATE epic_runs SET record_json='{\"id\":1}' WHERE id=?"
			args := []any{runID}
			queryEpic, want := epic, "cannot unmarshal"
			if kind == "withdrawal" {
				lifecycleResult(t, f.run("--json", "epic", "withdraw", epic, "--actor", "human:mark", "--reason", "Stop"), "epic.withdraw")
				assertPreApprovalPermission(t, f, epic, runID, "withdrawn")
				probe = "UPDATE epic_run_withdrawals SET record_json='{\"run_id\":1}' WHERE epic_run_id=?"
			} else if kind == "non-epic subject" {
				probe = "UPDATE epic_runs SET epic_id=? WHERE id=?"
				args = []any{task, runID}
				queryEpic, want = task, "no rows"
			} else if kind == "earlier version" {
				probe = "UPDATE epic_runs SET record_json=json_remove(record_json, '$.version') WHERE id=?"
				want = "earlier rehearsal build"
			}
			q, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = q.Close() }()
			tx, err := q.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			if _, err := tx.Exec(probe, args...); err != nil {
				t.Fatal(err)
			}
			if _, err := epicrun.RequireCurrent(tx, f.workspace, queryEpic, runID); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("permission with unreadable %s record: %v; want %q", kind, err, want)
			}
			if kind == "earlier version" {
				if run, err := epicrun.ForTask(tx, task); run != nil || err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("earlier rehearsal projection supplied a task target: %v, %v", run, err)
				}
			}
		})
	}
}
