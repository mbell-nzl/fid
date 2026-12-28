package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
)

func discoveredBlockerFixture(t *testing.T) (*statusFixture, string, string, string) {
	t.Helper()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	target := epicDoneChild(t, f, epic, "target")
	lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Original", "--verifier", "review:code", "--actor", "agent:builder", "--idempotency-key", "original"), "epic.validation.add")
	approveTestEpic(t, f, epic)
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Discovered blocker", "--lane", "standard", "--epic", epic, "--actor", "agent:builder", "--idempotency-key", "blocker"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	for _, relation := range []string{"blocks", "discovered_from"} {
		lifecycleResult(t, f.run("--json", "link", "add", task, relation, target, "--from-type", "issue", "--to-type", "issue", "--actor", "agent:builder", "--idempotency-key", relation), "link.add")
	}
	taken := selectionNext(t, f, "agent:builder")
	if taken["kind"] != "new" || taken["task"].(map[string]any)["id"] != task {
		t.Fatalf("discovered blocker not served under current approval: %v", taken)
	}
	return f, epic, task, taken["hold"].(map[string]any)["id"].(string)
}

func staleBlockerApproval(t *testing.T, f *statusFixture, epic, action string) {
	t.Helper()
	args := []string{"--json", "epic", "validation", action, epic}
	if action != "add" {
		args = append(args, "V1")
	}
	if action != "remove" {
		args = append(args, "--claim", "Changed", "--verifier", "review:code")
	}
	lifecycleResult(t, f.run(append(args, "--actor", "agent:builder", "--idempotency-key", "stale")...), "epic.validation."+action)
}

func TestEpicStaleApprovalPreservesStartedDiscoveredBlocker(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, kind, edit string }{
		{"live resume", "resume", "add"},
		{"interrupted resume", "resume", "remove"},
		{"rework", "rework", "update"},
		{"review", "review", "remove"},
		{"judge", "judge", "add"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic, task, hold := discoveredBlockerFixture(t)
			lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
			actor := "agent:builder"
			if tc.name == "interrupted resume" {
				lifecycleResult(t, f.run("--json", "park", "--hold", hold, "--actor", actor, "--interrupted", "--reason", "Session stopped", "--idempotency-key", "park"), "hold.park")
			}
			if tc.kind != "resume" {
				runGitForTest(t, f.workspace, "checkout", "-b", "blocker")
				writeBackupTestFile(t, filepath.Join(f.workspace, "notes.md"), "Fix the blocker\n")
				runGitForTest(t, f.workspace, "add", ".")
				runGitForTest(t, f.workspace, "commit", "-m", "Fix discovered blocker")
				lifecycleResult(t, f.run("--json", "check", "--hold", hold, "--actor", actor, "--idempotency-key", "check"), "check.execute")
				reviewHandoffTask(t, f, "handoff", task)
			}
			if tc.kind == "rework" {
				lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "changes", "human:courier", task), "review.record")
			}
			if tc.kind == "review" || tc.kind == "judge" {
				if tc.kind == "judge" {
					lifecycleResult(t, recordReviewTask(t, f, reviewInput(), "approve-review", "human:courier", task), "review.record")
				}
				f.workspace = gittest.AddWorktree(t, f.workspace)
				actor = "agent:independent"
			}
			staleBlockerApproval(t, f, epic, tc.edit)
			for _, rebuild := range []bool{false, true} {
				if rebuild {
					if got := f.run("rebuild"); got.err != nil {
						t.Fatalf("rebuild: %#v", got)
					}
				}
				for _, claim := range []bool{false, true} {
					args := []string{"--json", "next", "--epic", epic, "--actor", actor}
					op := "next.get"
					if claim {
						args = append(args, "--claim", "--model", "openai/gpt-6.1-sol")
						op = "next.claim"
					}
					got, _ := lifecycleResult(t, f.run(args...), op)
					kind := tc.kind
					if rebuild && kind == "rework" {
						kind = "resume"
					}
					if got["kind"] != kind || got["task"].(map[string]any)["id"] != task {
						t.Fatalf("started blocker stranded after %s (rebuild=%v): %v", tc.edit, rebuild, got)
					}
				}
			}
		})
	}
}

func TestEpicStaleApprovalStillBlocksClaimedUnstartedBlocker(t *testing.T) {
	t.Parallel()
	f, epic, task, _ := discoveredBlockerFixture(t)
	staleBlockerApproval(t, f, epic, "add")
	got := selectionNext(t, f, "agent:builder")
	if got["kind"] != "none" || got["task"] != nil || got["waiting"] != nil {
		t.Fatalf("unstarted blocker served under stale approval: %v", got)
	}
	for _, raw := range got["queue"].([]any) {
		entry := raw.(map[string]any)
		if entry["id"] == task {
			if entry["reason"] != "not-accepted" || entry["working"] == nil {
				t.Fatalf("unstarted hold lost its acceptance gate or reservation: %v", entry)
			}
			return
		}
	}
	t.Fatal("unstarted blocker missing from queue")
}

func TestEpicMovedDiscoveredBlockerSurvivesSourceReapproval(t *testing.T) {
	t.Parallel()
	f, source, task, hold := discoveredBlockerFixture(t)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--scheduling", "prioritised", "--title", "Destination", "--actor", "human:mark", "--idempotency-key", "destination"), "issue.create")
	destination := created["issue"].(map[string]any)["id"].(string)
	approveTestEpic(t, f, destination)
	lifecycleResult(t, f.run("--json", "issue", "move", task, "--epic", destination, "--actor", "human:mark", "--reason", "Move the started blocker", "--idempotency-key", "move"), "issue.move")
	assertResume := func() {
		t.Helper()
		if a := readPlanApproval(t, f, destination); a.State != "stale" {
			t.Fatalf("destination approval = %+v, want stale", a)
		}
		got := selectionNext(t, f, "agent:builder")
		if got["kind"] != "resume" || got["task"].(map[string]any)["id"] != task || got["hold"].(map[string]any)["id"] != hold {
			t.Fatalf("moved blocker lost its continuation: %v", got)
		}
	}
	assertResume()
	prior := readPlanApproval(t, f, source)
	approveTestEpic(t, f, source)
	if a := readPlanApproval(t, f, source); a.State != "current" || a.ID == prior.ID {
		t.Fatalf("source was not re-approved: %+v", a)
	}
	assertResume()
	if got := f.run("rebuild"); got.err != nil {
		t.Fatalf("rebuild: %#v", got)
	}
	assertResume()
}

// Use the old approval wire format in an otherwise valid Event history.
// Rebuild admits it as a historical start without calling today's start gate.
func replayHistoricalBlockerApproval(t *testing.T, f *statusFixture) {
	t.Helper()
	found := false
	for _, path := range mustJournalPaths(t, f.workspace) {
		raw := mustReadCommandFile(t, path)
		changed := false
		for _, line := range splitJournalLines(raw) {
			var event journal.Event
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatal(err)
			}
			switch event.EventType {
			case "epic.approve":
				decision := event.Effects[0].Values
				var full epicplan.Binding
				if err := json.Unmarshal([]byte(decision["binding_json"].(string)), &full); err != nil {
					t.Fatal(err)
				}
				legacy := epicplan.ListBinding(full.Snapshot.Validations, full.Generation)
				binding, err := json.Marshal(legacy)
				if err != nil {
					t.Fatal(err)
				}
				decision["binding_id"], decision["binding_json"] = legacy.Digest, string(binding)
				found = true
			case "task.started":
				// Historical starts could not record a document-bound approval.
				last := event.Effects[len(event.Effects)-1].Values
				var receipt map[string]any
				if err := json.Unmarshal([]byte(last["result_json"].(string)), &receipt); err != nil {
					t.Fatal(err)
				}
				delete(receipt["fields"].(map[string]any), "approved_brief")
				encoded, err := journal.MarshalCanonicalJSON(receipt)
				if err != nil {
					t.Fatal(err)
				}
				last["result_json"] = string(encoded)
			default:
				continue
			}
			edited, err := journal.MarshalCanonicalJSON(event)
			if err != nil {
				t.Fatal(err)
			}
			raw = bytes.Replace(raw, []byte(line), edited, 1)
			changed = true
		}
		if changed {
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !found {
		t.Fatal("fixture has no approval Event")
	}
	if got := f.run("rebuild"); got.err != nil {
		t.Fatalf("historical rebuild: %#v", got)
	}
}

func TestEpicHistoricalStartedBlockerContinuation(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"move", "unlink", "source reapproval"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			f, source, task, hold := discoveredBlockerFixture(t)
			target := readPlanApproval(t, f, source).Binding.Snapshot.Tasks[0].ID
			lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"), "task.start")
			replayHistoricalBlockerApproval(t, f)
			if a := readPlanApproval(t, f, source); a.State != "stale" || a.Binding.Snapshot != nil {
				t.Fatalf("historical approval = %+v", a)
			}
			assertResume := func() {
				t.Helper()
				got := selectionNext(t, f, "agent:builder")
				if got["kind"] != "resume" || got["task"].(map[string]any)["id"] != task || got["hold"].(map[string]any)["id"] != hold {
					t.Fatalf("historical blocker lost its continuation: %v", got)
				}
			}
			assertResume()
			switch action {
			case "move":
				created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--scheduling", "prioritised", "--title", "Destination", "--actor", "human:mark", "--idempotency-key", "destination"), "issue.create")
				destination := created["issue"].(map[string]any)["id"].(string)
				approveTestEpic(t, f, destination)
				lifecycleResult(t, f.run("--json", "issue", "move", task, "--epic", destination, "--actor", "human:mark", "--reason", "Move started work", "--idempotency-key", "move"), "issue.move")
				if a := readPlanApproval(t, f, destination); a.State != "stale" {
					t.Fatalf("destination approval = %+v, want stale", a)
				}
			case "unlink":
				lifecycleResult(t, f.run("--json", "link", "remove", task, "blocks", target, "--from-type", "issue", "--to-type", "issue", "--actor", "agent:builder", "--idempotency-key", "unlink"), "link.remove")
			case "source reapproval":
				approveTestEpic(t, f, source)
			}
			assertResume()
			if got := f.run("rebuild"); got.err != nil {
				t.Fatalf("rebuild: %#v", got)
			}
			assertResume()
		})
	}
}

func TestEpicHistoricalUnstartedBlockerRequiresApproval(t *testing.T) {
	t.Parallel()
	f, epic, task, hold := discoveredBlockerFixture(t)
	replayHistoricalBlockerApproval(t, f)
	got := selectionNext(t, f, "agent:builder")
	if got["kind"] != "none" {
		t.Fatalf("historical unstarted blocker served: %v", got)
	}
	start := []string{"--json", "start", "--hold", hold, "--actor", "agent:builder", "--idempotency-key", "start"}
	before := startEventCount(t, f.workspace)
	refused := f.run(start...)
	assertJSONFailureCode(t, refused.stderr, "task.start", "transition-not-permitted")
	if startEventCount(t, f.workspace) != before {
		t.Fatal("refused start wrote an Event")
	}
	approveTestEpic(t, f, epic)
	started, _ := lifecycleResult(t, f.run(start...), "task.start")
	if started["task_id"] != task || started["status"] != "in_progress" {
		t.Fatalf("start after full approval = %v", started)
	}
}
