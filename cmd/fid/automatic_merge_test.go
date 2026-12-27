package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func automaticFixture(t *testing.T) (*statusFixture, string, map[string]any) {
	t.Helper()
	f, task := mergePolicyFixture(t, "standard")
	approveMergeFixture(t, f, task, "standard")
	in := judgeInput("MERGE")
	delete(in, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, f, in, "judge", "agent:sol-judge", task), "review.record")
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	return f, task, shown["handoff"].(map[string]any)
}

func TestAutomaticMergeRecordAdmission(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"ready", "wrong head", "wrong handoff", "person", "held"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, task, h := automaticFixture(t)
			head, handoff, actor := h["head"].(string), h["id"].(string), "agent:loop"
			switch name {
			case "wrong head":
				head = strings.Repeat("a", 40)
			case "wrong handoff":
				handoff = "HOF-absent"
			case "person":
				actor = "human:mark"
			case "held":
				lifecycleResult(t, f.run("--json", "hold", task, "--actor", "human:mark", "--reason", "Wait"), "task.hold")
			}
			before := startEventCount(t, f.workspace)
			got := f.run("--json", "merge", "record", task, "--handoff", handoff, "--head", head, "--actor", actor, "--attempt", "attempt")
			if name != "ready" {
				if got.err == nil || startEventCount(t, f.workspace) != before {
					t.Fatalf("refusal mutated ledger: %+v", got)
				}
				return
			}
			r, _ := lifecycleResult(t, got, "merge.record")
			if r["actor"] != actor || r["head"] != head || r["handoff_id"] != handoff {
				t.Fatalf("record=%v", r)
			}

			count := startEventCount(t, f.workspace)
			retried, _ := lifecycleResult(t, f.run("--json", "merge", "record", task, "--handoff", handoff, "--head", head, "--actor", actor, "--attempt", "attempt"), "merge.record")
			if retried["id"] != r["id"] || startEventCount(t, f.workspace) != count {
				t.Fatal("intent retry appended or replaced the record")
			}
			shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			if _, ok := shown["merge"]; ok || shown["merge_readiness"].(map[string]any)["ready"] != true {
				t.Fatalf("intent changed task: %v", shown)
			}
			if fmt.Sprint(shown["judge_rounds"]) == "[]" {
				t.Fatal("missing judge")
			}
		})
	}
}

func recordAutomaticIntent(t *testing.T, f *statusFixture, task string, h map[string]any) string {
	t.Helper()
	r, _ := lifecycleResult(t, f.run("--json", "merge", "record", task, "--handoff", h["id"].(string), "--head", h["head"].(string), "--actor", "agent:loop", "--attempt", "attempt"), "merge.record")
	return r["id"].(string)
}

func confirmAutomaticIntent(t *testing.T, f *statusFixture, task string, h map[string]any) {
	t.Helper()
	id := recordAutomaticIntent(t, f, task, h)
	lifecycleResult(t, f.run("--json", "merge", "finish", id, "--outcome", "merged", "--merge-commit", strings.Repeat("b", 40), "--actor", "agent:loop"), "merge.finish")
}

func observeAutomaticFixture(t *testing.T, f *statusFixture, task string, h map[string]any, head string) (mergework.Options, mergerecord.Merge, github.PullRequest) {
	t.Helper()
	conn, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var tree string
	if err := conn.QueryRow(`SELECT json_extract(record_json,'$.tree') FROM handoffs WHERE id=?`, h["id"]).Scan(&tree); err != nil {
		t.Fatal(err)
	}
	identity, err := github.ParsePRURL(h["pr"].(string))
	if err != nil {
		t.Fatal(err)
	}
	now := f.clock()
	pr := github.PullRequest{Number: identity.Number, URL: h["pr"].(string), State: "MERGED", Merged: true, MergedAt: &now, MergeCommit: strings.Repeat("b", 40), HeadSHA: head, BaseRef: "trunk", BaseRepository: identity.Repository}
	options := mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, TaskID: task, Actor: "agent:observer", Clock: f.clock}
	m, err := mergework.RecordMerge(options, h["id"].(string), pr, tree)
	if err != nil {
		t.Fatal(err)
	}
	return options, m, pr
}

func automaticState(t *testing.T, root string) string {
	t.Helper()
	var state strings.Builder
	for _, table := range []string{"automatic_merge_intents", "automatic_merge_outcomes", "merge_observations", "merge_calls", "automatic_merge_stops", "automatic_merge_clears"} {
		r := executeCommandForTest(root, "sql", "SELECT * FROM "+table+" ORDER BY rowid")
		if r.err != nil {
			t.Fatalf("%s: %+v", table, r)
		}
		state.WriteString(r.stdout)
	}
	return state.String()
}

func TestAutomaticMergeAttribution(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"automatic", "person after unused intent", "person without intent"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, task, h := automaticFixture(t)
			switch name {
			case "automatic":
				confirmAutomaticIntent(t, f, task, h)
			case "person after unused intent":
				recordAutomaticIntent(t, f, task, h)
			}
			head := h["head"].(string)
			if name == "person after unused intent" {
				// The new head has the same handed-off tree as the attempted head.
				head = strings.Repeat("c", 40)
			}
			options, m, pr := observeAutomaticFixture(t, f, task, h, head)
			auto := name == "automatic"
			wantAttribution := mergerecord.Manual
			if auto {
				wantAttribution = mergerecord.Automatic
			}
			if m.Attribution != wantAttribution || m.Automatic != auto || (m.IntentID != "") != auto {
				t.Fatalf("merge=%+v, want attribution %q", m, wantAttribution)
			}
			if _, err := mergework.RecordCI(options, m.ID, pr.BaseRepository, completedCI(pr)); err != nil {
				t.Fatal(err)
			}
			conn, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			stop, err := mergerecord.ActiveStop(conn)
			if err != nil || (stop != "") != auto {
				t.Fatalf("stop=%q/%v, want %t", stop, err, auto)
			}
			call, err := reviewrecord.FirstCall(conn, h["id"].(string))
			if err != nil {
				t.Fatal(err)
			}
			if call != nil {
				t.Fatalf("person call=%+v for %s", call, name)
			}
			shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			judge := shown["judge_rounds"].([]any)[0].(map[string]any)
			if judge["person_call"] != nil || judge["agrees"] != nil {
				t.Fatalf("automatic counted as person agreement: %v", judge)
			}
			if auto {
				text := f.run("show", task)
				if text.err != nil || !strings.Contains(text.stdout, "merged automatically") {
					t.Fatalf("show=%+v", text)
				}
				status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
				merged := status["merged"].([]any)
				if len(merged) != 1 || merged[0].(map[string]any)["automatic"] != true {
					t.Fatalf("MERGED=%v", merged)
				}
				text = f.run("status")
				if text.err != nil || !strings.Contains(text.stdout, "merged automatically") {
					t.Fatalf("status=%+v", text)
				}
			}
			before := automaticState(t, f.workspace)
			runFIDCommand(t, f.workspace, "rebuild")
			if after := automaticState(t, f.workspace); after != before {
				t.Fatal("replay changed attribution")
			}
		})
	}
}

// secondReadyMergeFixture creates another ready task in a linked worktree
// at the same head, sharing the first task's temporary ledger.
func secondReadyMergeFixture(t *testing.T, f *statusFixture) (*statusFixture, string) {
	t.Helper()
	secondTree := gittest.AddWorktree(t, f.workspace)
	secondCopy := *f
	secondCopy.workspace = secondTree
	second := &secondCopy
	created, _ := lifecycleResult(t, second.run("--json", "issue", "create", "--kind", "task", "--title", "Next merge", "--lane", "standard", "--actor", "human:mark", "--idempotency-key", "second-create"), "issue.create")
	other := created["issue"].(map[string]any)["id"].(string)
	take, _ := lifecycleResult(t, second.run("--json", "next", "--claim", "--actor", "agent:builder2", "--model", "codex/gpt-6.1-sol"), "next.claim")
	hold := take["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, second.run("--json", "start", "--hold", hold, "--actor", "agent:builder2", "--idempotency-key", "second-start"), "task.start")
	lifecycleResult(t, second.run("--json", "handoff", "--hold", hold, "--actor", "agent:builder2", "--pr", "https://github.com/mbell-nzl/fid/pull/64", "--idempotency-key", "second-handoff"), "task.handoff")
	lifecycleResult(t, recordReviewTask(t, second, reviewInput(), "second-primary", "human:courier", other), "review.record")
	in := judgeInput("MERGE")
	delete(in, "lane_raise")
	lifecycleResult(t, recordReviewTask(t, second, in, "second-judge", "agent:sol-judge", other), "review.record")
	return second, other
}

func TestAutomaticMergeStopClearReplayBackup(t *testing.T) {
	t.Parallel()
	f, task, h := automaticFixture(t)
	confirmAutomaticIntent(t, f, task, h)
	second, other := secondReadyMergeFixture(t, f)
	options, m, pr := observeAutomaticFixture(t, f, task, h, h["head"].(string))
	ci := completedCI(pr)
	if _, err := mergework.RecordCI(options, m.ID, pr.BaseRepository, ci); err != nil {
		t.Fatal(err)
	}
	assertStopped := func(want bool) {
		t.Helper()
		shown, _ := lifecycleResult(t, second.run("--json", "show", other), "issue.show")
		ready := shown["merge_readiness"].(map[string]any)
		if strings.Contains(fmt.Sprint(ready["missing"]), "automatic-merges-stopped") != want {
			t.Fatalf("readiness=%v", ready)
		}
		status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
		found := false
		for _, entry := range status["needs_you"].([]any) {
			item := entry.(map[string]any)
			if item["kind"] == "automatic-merges-stopped" {
				found = true
				if !strings.Contains(item["next_action"].(string), `fid merge clear --actor human:mark --reason`) {
					t.Fatalf("missing full clear: %v", item)
				}
			}
		}
		if found != want {
			t.Fatalf("status=%v", status)
		}
	}
	assertStopped(true)
	shown, _ := lifecycleResult(t, second.run("--json", "show", other), "issue.show")
	oh := shown["handoff"].(map[string]any)
	before := startEventCount(t, f.workspace)
	refused := second.run("--json", "merge", "record", other, "--head", oh["head"].(string), "--handoff", oh["id"].(string), "--actor", "agent:loop", "--attempt", "second")
	if refused.err == nil || startEventCount(t, f.workspace) != before {
		t.Fatal("record allowed while stopped")
	}
	refused = f.run("--json", "merge", "clear", "--actor", "agent:loop", "--reason", "Resume")
	if refused.err == nil || !strings.Contains(refused.stderr, "authority-denied") || startEventCount(t, f.workspace) != before {
		t.Fatalf("agent clear=%+v", refused)
	}
	refused = f.run("--json", "merge", "clear", "--actor", "human:mark", "--reason", " ")
	if refused.err == nil || !strings.Contains(refused.stderr, "invalid-argument") || startEventCount(t, f.workspace) != before {
		t.Fatalf("blank reason clear=%+v", refused)
	}
	runFIDCommand(t, f.workspace, "rebuild")
	assertStopped(true)
	lifecycleResult(t, f.run("--json", "merge", "clear", "--actor", "human:mark", "--reason", "Investigated the failure"), "merge.clear")
	assertStopped(false)
	// Reobserving the same result cannot undo the clear.
	if _, err := mergework.RecordCI(options, m.ID, pr.BaseRepository, ci); err != nil {
		t.Fatal(err)
	}
	assertStopped(false)
	runFIDCommand(t, f.workspace, "rebuild")
	assertStopped(false)
	beforeState := automaticState(t, f.workspace)
	backup := newBackupFixture(t)
	backup.setTarget(backup.target)
	decodeBackupSuccess(t, backup.backup(f.workspace, "--json"))
	id, err := config.ReadProjectIdentity(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	restored := backup.restoreWorkspace(id)
	decodeRestoreSuccess(t, backup.restore(restored, "--json"))
	if automaticState(t, restored) != beforeState {
		t.Fatal("backup restore lost automatic merge state")
	}
	// A later failure stops again after the person's clear.
	ci.Runs[0].Attempt++
	if _, err := mergework.RecordCI(options, m.ID, pr.BaseRepository, ci); err != nil {
		t.Fatal(err)
	}
	assertStopped(true)
}

func TestAutomaticMergeJournalAdmission(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"valid", "agent clear", "wrong actor", "wrong head", "unready policy", "legacy", "extra effect", "derived stop", "null attempt key", "empty attempt key", "mis-cased attempt key", "numeric attempt key"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, task, h := automaticFixture(t)
			recordAutomaticIntent(t, f, task, h)
			var event journal.Event
			err := journal.Visit(filepath.Join(config.LedgerDir(f.workspace), config.JournalDirName), func(e journal.Event) (bool, error) {
				if e.EventType == "merge.automatic-recorded" {
					event = e
					return true, nil
				}
				return false, nil
			})
			if err != nil || event.EventType == "" {
				t.Fatalf("read intent: %v", err)
			}
			conn, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			// Isolated projection fixture: remove the existing intent to test admission
			// immediately before its original insert, without changing its journal.
			if _, err := conn.Exec(`DELETE FROM automatic_merge_intents`); err != nil {
				t.Fatal(err)
			}
			var intent mergerecord.Intent
			if err := json.Unmarshal([]byte(event.Effects[0].Values["record_json"].(string)), &intent); err != nil {
				t.Fatal(err)
			}
			switch name {
			case "agent clear":
				event.EventType, event.CommandName, event.Aggregate.Type = "merge.automatic-cleared", "merge.clear", "merge-clear"
				event.Effects = []journal.Effect{{Op: "insert", Table: "automatic_merge_clears", PK: map[string]any{"id": intent.ID}, Values: map[string]any{"stop_id": "CIR-absent", "actor": intent.Actor, "reason": "Resume", "at": intent.At}}}
			case "wrong actor":
				event.ActorV2.ActorID = "other"
			case "wrong head":
				intent.Head = strings.Repeat("a", 40)
				event.Effects[0].Values["head"] = intent.Head
			case "unready policy":
				lane := intent.Policy.Lanes["standard"]
				lane.AutoMerge = false
				intent.Policy.Lanes["standard"] = lane
			case "legacy":
				event.EventSchema = 1
			case "extra effect":
				event.Effects = append(event.Effects, event.Effects[0])
			case "derived stop":
				event.Effects[0].Table = "automatic_merge_stops"
			}
			if name == "wrong head" || name == "unready policy" {
				raw, err := json.Marshal(intent)
				if err != nil {
					t.Fatal(err)
				}
				event.Effects[0].Values["record_json"] = string(raw)
			}
			if replacement, ok := map[string]string{
				"null attempt key":      `"attempt_key":null`,
				"empty attempt key":     `"attempt_key":""`,
				"mis-cased attempt key": `"ATTEMPT_KEY":"fresh"`,
				"numeric attempt key":   `"attempt_key":123`,
			}[name]; ok {
				raw := event.Effects[0].Values["record_json"].(string)
				malformed := strings.Replace(raw, `"attempt_key":"attempt"`, replacement, 1)
				if malformed == raw {
					t.Fatal("fixture missing attempt key")
				}
				event.Effects[0].Values["record_json"] = malformed
			}
			err = journal.DryRunProjectEvent(conn, event)
			if (err == nil) != (name == "valid") {
				t.Fatalf("admission=%v for %s", err, name)
			}
			var count int
			if err := conn.QueryRow(`SELECT count(*) FROM automatic_merge_intents`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("dry-run changed projection: %d/%v", count, err)
			}
		})
	}
}

func TestAutomaticMergeStopConditions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, conclusion, event string
		automatic, stop         bool
	}{
		{"failed push", "failure", "push", true, true},
		{"neutral push follows CI evaluator", "neutral", "push", true, true},
		{"successful push", "success", "push", true, false},
		{"skipped push", "skipped", "push", true, false},
		{"other event", "failure", "workflow_dispatch", true, false},
		{"person merge", "failure", "push", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, task, h := automaticFixture(t)
			if tc.automatic {
				confirmAutomaticIntent(t, f, task, h)
			}
			options, m, pr := observeAutomaticFixture(t, f, task, h, h["head"].(string))
			ci := completedCI(pr)
			ci.Runs[0].Conclusion, ci.Runs[0].Event = tc.conclusion, tc.event
			if _, err := mergework.RecordCI(options, m.ID, pr.BaseRepository, ci); err != nil {
				t.Fatal(err)
			}
			conn, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			stop, err := mergerecord.ActiveStop(conn)
			if err != nil || (stop != "") != tc.stop {
				t.Fatalf("stop=%q/%v, want %t", stop, err, tc.stop)
			}
		})
	}
}
