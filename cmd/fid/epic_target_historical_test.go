package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/checkread"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

// These archives were written by the base revision, when the rehearsal
// command existed but ordinary start, check and hand-off receipts had no
// run target. Both the installed and rehearsal builds must recover them.
func TestPreApprovalHistoricalTaskReceipts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		archive, epic, task, run, handoff, check string
	}{
		{"base-empty-check.zip", "FID-d9101d", "FID-f35de8", "EPR-1e0da6", "HOF-382b65", ""},
		{"base-named-check.zip", "FID-6bfc0d", "FID-4428ba", "EPR-8e0a54", "HOF-fc200f", "CHK-8b53fb"},
	} {
		t.Run(tc.archive, func(t *testing.T) {
			t.Parallel()
			f := &statusFixture{t: t, workspace: gittest.NewWorkspace(t), home: t.TempDir(), configHome: t.TempDir(), clock: func() time.Time { return time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC) }}
			archive, err := filepath.Abs(filepath.Join("testdata", "epic-target", tc.archive))
			if err != nil {
				t.Fatal(err)
			}
			lifecycleResult(t, f.run("--json", "export", "import", archive, "--repository", f.workspace, "--idempotency-key", "import-base"), "export.import")
			assertHistoricalReceiptsNeedTargetsOnAdmission(t, f.workspace, "epic/"+tc.epic)
			for _, withdraw := range []bool{false, true} {
				if withdraw {
					lifecycleResult(t, f.run("--json", "epic", "withdraw", tc.epic, "--actor", "human:mark", "--reason", "End recovered rehearsal"), "epic.withdraw")
				}
				if rebuilt := f.run("rebuild"); rebuilt.err != nil {
					t.Fatalf("rebuild historical receipts: %#v", rebuilt)
				}
				assertHistoricalTaskReceipts(t, f, tc.epic, tc.task, tc.run, tc.handoff, tc.check)
			}
			updatedArchive := filepath.Join(t.TempDir(), "recovered.zip")
			lifecycleResult(t, f.run("--json", "export", "create", updatedArchive), "export.create")
			imported := *f
			imported.workspace = gittest.NewWorkspace(t)
			lifecycleResult(t, imported.run("--json", "export", "import", updatedArchive, "--repository", imported.workspace, "--idempotency-key", "import-recovered"), "export.import")
			assertHistoricalTaskReceipts(t, &imported, tc.epic, tc.task, tc.run, tc.handoff, tc.check)
		})
	}
}

func assertHistoricalTaskReceipts(t *testing.T, f *statusFixture, epic, task, run, handoffID, checkID string) {
	t.Helper()
	branch := "epic/" + epic
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	if target, ok := shown["target"].(map[string]any); !ok || target["run_id"] != run || target["branch"] != branch {
		t.Fatalf("historical work lost its run target: %v", shown["target"])
	}
	issue := shown["issue"].(map[string]any)
	if issue["status"] != "in_review" || issue["lane"] != "standard" {
		t.Fatalf("historical hand-off lost its state or raised lane: %v", issue)
	}
	handoff := shown["handoff"].(map[string]any)
	if handoff["id"] != handoffID || handoff["target"] != nil {
		t.Fatalf("historical hand-off was lost or falsely bound to the epic branch: %v", handoff)
	}
	if checkID != "" {
		checks := shown["checks"].([]any)
		if len(checks) != 1 {
			t.Fatalf("historical named check was lost: %v", checks)
		}
		check := checks[0].(map[string]any)
		start := check["start"].(map[string]any)
		if start["id"] != checkID || start["target"] != nil || check["result"].(map[string]any)["outcome"] != "passed" || check["satisfied"] == true {
			t.Fatalf("historical check was lost or counted as run evidence: %v", check)
		}
		assertHistoricalCheckNeedsFreshEvidence(t, f.workspace, task, checkID, epicrecord.TaskTarget{RunID: run, Branch: branch})
	}
	if readiness := shown["merge_readiness"].(map[string]any); readiness["ready"] != false {
		t.Fatalf("historical hand-off ready for ordinary merging: %v", readiness)
	}
	before := startEventCount(t, f.workspace)
	merge := f.run("--json", "merge", "record", task, "--handoff", handoffID, "--head", handoff["head"].(string), "--attempt", "ordinary-attempt", "--actor", "agent:merger")
	done := runDone(t, f, func(context.Context, []string, []string) github.Result {
		t.Fatal("historical run work contacted GitHub for ordinary completion")
		return github.Result{}
	}, "--json", "done", task, "--actor", "agent:finisher")
	for _, refused := range []commandExecutionResult{merge, done} {
		if refused.err == nil || !strings.Contains(refused.stderr, branch) {
			t.Fatalf("historical task escaped to ordinary merging: %#v", refused)
		}
	}
	if startEventCount(t, f.workspace) != before {
		t.Fatal("historical task recorded ordinary merge or completion")
	}
}

// The recorded policy is old, but an attempt to append the same unbound
// work now must fail. Rebuild each prefix as it stood before the receipt.
func assertHistoricalReceiptsNeedTargetsOnAdmission(t *testing.T, root, branch string) {
	t.Helper()
	paths := mustJournalPaths(t, root)
	if len(paths) != 1 {
		t.Fatalf("expected one historical journal piece, got %v", paths)
	}
	path := paths[0]
	original := mustReadCommandFile(t, path)
	lines := splitJournalLines(original)
	var snapshot journal.Event
	for i, line := range lines {
		var event journal.Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		switch event.EventType {
		case "policy.snapshotted":
			snapshot = event
			continue
		case "task.started", "check.started", "check.completed", "task.handed-off":
		default:
			continue
		}
		writeBackupTestFile(t, path, strings.Join(lines[:i], "\n")+"\n")
		if _, err := journal.RebuildWorkspace(root, fidmigrations.FS); err != nil {
			t.Fatalf("rebuild prefix before %s: %v", event.EventType, err)
		}
		conn, err := reviewwork.OpenProjection(root)
		if err != nil {
			t.Fatal(err)
		}
		err = journal.DryRunProjectEvent(conn, event)
		if err == nil || !strings.Contains(err.Error(), "must target "+branch) {
			t.Errorf("new %s without run target must be refused: %v", event.EventType, err)
		}
		if event.EventType == "task.started" {
			assertTargetRuleCutover(t, conn, snapshot, event, branch)
		}
		if closeErr := conn.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	writeBackupTestFile(t, path, string(original))
}

// A portable archive has no Git objects. Evaluate the recovered check at
// its own recorded tree and definition to isolate the missing run evidence.
func assertHistoricalCheckNeedsFreshEvidence(t *testing.T, root, task, checkID string, target epicrecord.TaskTarget) {
	t.Helper()
	conn, err := reviewwork.OpenProjection(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	records, err := checkread.Read(conn, task)
	if err != nil || len(records) != 1 {
		t.Fatalf("read historical check: %v, %v", records, err)
	}
	start := records[0].Start
	var raw string
	if err := conn.QueryRow(`SELECT effective_json FROM policy_snapshots WHERE sequence=?`, start.PolicySnapshot).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var effective policy.Effective
	if err := json.Unmarshal([]byte(raw), &effective); err != nil {
		t.Fatal(err)
	}
	required := []string{"probe"}
	ordinary := checkread.Evaluate(task, start.Tree.Tree, required, effective.Checks, records)
	if ordinary.LatestResultIDs["probe"] != checkID || !ordinary.Satisfied("probe") {
		t.Fatalf("historical check lost its original result: %v", ordinary)
	}
	run := checkread.EvaluateTarget(task, start.Tree.Tree, &target, required, effective.Checks, records)
	if !slices.Equal(run.Missing, required) || run.Satisfied("probe") {
		t.Fatalf("historical check qualified as run evidence: %v", run)
	}
}

// A return to an earlier policy digest cannot reopen the historical receipt
// grammar after the required target rules have appeared in the journal.
func assertTargetRuleCutover(t *testing.T, conn *sql.DB, snapshot, start journal.Event, branch string) {
	t.Helper()
	var effective policy.Effective
	if err := json.Unmarshal([]byte(snapshot.Effects[0].Values["effective_json"].(string)), &effective); err != nil {
		t.Fatal(err)
	}
	oldVersion := effective.RulesVersion
	for i, version := range []int{policy.EpicTaskTargetRulesVersion, oldVersion} {
		effective.RulesVersion = version
		raw, err := effective.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		snapshot.Aggregate.Sequence = i + 2
		snapshot.Effects[0].PK["sequence"] = snapshot.Aggregate.Sequence
		snapshot.Effects[0].Values["effective_json"] = string(raw)
		snapshot.Effects[0].Values["digest"] = effective.Digest()
		snapshot.OccurredAt = start.OccurredAt
		snapshot.EventID, err = journal.FormatEventID(snapshot.OccurredAt, 100+i)
		if err != nil {
			t.Fatal(err)
		}
		if err := projectHistoricalReceipt(t, conn, snapshot); err != nil {
			t.Fatalf("project policy version %d: %v", version, err)
		}
	}
	var err error
	start.EventID, err = journal.FormatEventID(start.OccurredAt, 102)
	if err != nil {
		t.Fatal(err)
	}
	start.Effects[len(start.Effects)-1].Values["result_event_id"] = start.EventID
	if err := projectHistoricalReceipt(t, conn, start); err == nil || !strings.Contains(err.Error(), "must target "+branch) {
		t.Errorf("replay after the target rules took effect must refuse an unbound start: %v", err)
	}
}

func projectHistoricalReceipt(t *testing.T, conn *sql.DB, event journal.Event) error {
	t.Helper()
	hash, err := journal.HashEvent(event)
	if err != nil {
		t.Fatal(err)
	}
	return journal.ProjectEvent(conn, journal.ProjectionInput{Event: event, EventHash: hash, File: "2026-12-29.jsonl", Line: 1, Offset: 1})
}
