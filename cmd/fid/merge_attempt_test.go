package main

import (
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestMergeAttemptWithoutEndingIsUnclear(t *testing.T) {
	t.Parallel()
	f, task, h := automaticFixture(t)
	recordAutomaticIntent(t, f, task, h)
	_, m, _ := observeAutomaticFixture(t, f, task, h, h["head"].(string))
	if m.Automatic {
		t.Fatalf("an intent alone credited the loop: %+v", m)
	}
	shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
	if shown["merge"].(map[string]any)["attribution"] != "unclear" {
		t.Fatalf("merge=%v", shown["merge"])
	}
}

func TestMergeAttemptOtherHandoffSameHead(t *testing.T) {
	t.Parallel()
	f, task, h := automaticFixture(t)
	recordAutomaticIntent(t, f, task, h)
	second, other := secondReadyMergeFixture(t, f)
	shown, _ := lifecycleResult(t, second.run("--json", "show", other), "issue.show")
	oh := shown["handoff"].(map[string]any)
	if h["id"] == oh["id"] || h["head"] != oh["head"] {
		t.Fatalf("want distinct hand-offs at the same head, got %v and %v", h, oh)
	}
	options, m, pr := observeAutomaticFixture(t, second, other, oh, oh["head"].(string))
	if m.Attribution != mergerecord.Manual || m.Automatic || m.IntentID != "" {
		t.Errorf("merge=%+v, want manual attribution", m)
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
	if err != nil || stop != "" {
		t.Fatalf("manual merge stopped automatic merges: stop=%q, err=%v", stop, err)
	}
}

func TestMergeAttemptEndings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, ending, attribution string
		late, stop                bool
	}{
		{"refused then manual same head", "refused", "manual", false, false},
		{"confirmed before observation", "merged", "automatic", false, true},
		{"success for different merge commit", "merged", "manual", false, false},
		{"unknown reply", "unknown", "unclear", false, true},
		{"interrupted before ending", "", "unclear", false, true},
		{"late confirmation", "merged", "automatic", true, true},
		{"late refusal", "refused", "manual", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, task, h := automaticFixture(t)
			record := func(key string) map[string]any {
				t.Helper()
				r, _ := lifecycleResult(t, f.run("--json", "merge", "record", task, "--handoff", h["id"].(string), "--head", h["head"].(string), "--actor", "agent:loop", "--attempt", key), "merge.record")
				return r
			}
			first := record("attempt-one")
			if retry := record("attempt-one"); retry["id"] != first["id"] {
				t.Fatal("retry allocated another intent")
			}
			finish := func(id, outcome, commit string) {
				t.Helper()
				args := []string{"--json", "merge", "finish", id, "--outcome", outcome, "--actor", "agent:loop"}
				if commit != "" {
					args = append(args, "--merge-commit", commit)
				}
				lifecycleResult(t, f.run(args...), "merge.finish")
				count := startEventCount(t, f.workspace)
				lifecycleResult(t, f.run(args...), "merge.finish")
				if startEventCount(t, f.workspace) != count {
					t.Fatal("ending retry appended an event")
				}
			}
			finish(first["id"].(string), "refused", "")
			second := record("attempt-two")
			if second["id"] == first["id"] {
				t.Fatal("new attempt reused an intent")
			}
			commit := ""
			if tc.ending == "merged" {
				commit = strings.Repeat("b", 40)
				if tc.name == "success for different merge commit" {
					commit = strings.Repeat("c", 40)
				}
			}
			if !tc.late && tc.ending != "" {
				finish(second["id"].(string), tc.ending, commit)
			}
			o, m, pr := observeAutomaticFixture(t, f, task, h, h["head"].(string))
			if tc.late {
				if m.Automatic {
					t.Fatal("credited an unfinished attempt")
				}
				finish(second["id"].(string), "unknown", "")
				finish(second["id"].(string), tc.ending, commit)
			}
			before := startEventCount(t, f.workspace)
			retry, err := mergework.RecordMerge(o, m.HandoffID, pr, m.HeadTree)
			if err != nil || retry.ID != m.ID || retry.Automatic != (tc.attribution == "automatic") || startEventCount(t, f.workspace) != before {
				t.Fatalf("observation retry=%+v, err=%v", retry, err)
			}
			if got := record("attempt-two"); got["id"] != second["id"] {
				t.Fatal("attempt retry after observation did not return original")
			}
			if _, err := mergework.RecordCI(o, m.ID, pr.BaseRepository, completedCI(pr)); err != nil {
				t.Fatal(err)
			}
			conn, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			call, err := reviewrecord.FirstCall(conn, m.HandoffID)
			if err != nil || call != nil {
				t.Fatalf("observation invented a person's call: %+v/%v", call, err)
			}
			stop, err := mergerecord.ActiveStop(conn)
			if err != nil || (stop != "") != tc.stop {
				t.Fatalf("stop=%q/%v, want %t", stop, err, tc.stop)
			}
			assertAttribution := func() {
				t.Helper()
				shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
				status, _ := lifecycleResult(t, f.run("--json", "status"), "project.status")
				if shown["merge"].(map[string]any)["attribution"] != tc.attribution || status["merged"].([]any)[0].(map[string]any)["attribution"] != tc.attribution {
					t.Fatalf("show=%v, status=%v", shown["merge"], status["merged"])
				}
				wantText := map[string]string{"automatic": "merged automatically", "manual": "merged manually", "unclear": "merged (attribution unclear)"}[tc.attribution]
				for _, args := range [][]string{{"show", task}, {"status"}} {
					got := f.run(args...)
					if got.err != nil || !strings.Contains(strings.Join(strings.Fields(got.stdout), " "), wantText) {
						t.Fatalf("%v missing attribution: %+v", args, got)
					}
				}
			}
			assertAttribution()
			state := automaticState(t, f.workspace)
			runFIDCommand(t, f.workspace, "rebuild")
			if automaticState(t, f.workspace) != state {
				t.Fatal("replay changed merge state")
			}
			assertAttribution()
		})
	}
}

func TestMergeAttemptOverlappingEndings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		ending      string
		attribution string
	}{
		{mergerecord.Merged, mergerecord.Automatic},
		{mergerecord.Unknown, mergerecord.Unclear},
	} {
		t.Run(tc.ending, func(t *testing.T) {
			t.Parallel()
			f, task, h := automaticFixture(t)
			first := recordAutomaticIntent(t, f, task, h)
			second, _ := lifecycleResult(t, f.run("--json", "merge", "record", task, "--handoff", h["id"].(string), "--head", h["head"].(string), "--actor", "agent:loop", "--attempt", "second-attempt"), "merge.record")
			if second["id"] == first {
				t.Fatal("overlapping attempts reused an intent")
			}
			// Both requests are outstanding before either gets a reply.
			args := []string{"--json", "merge", "finish", first, "--outcome", tc.ending, "--actor", "agent:loop"}
			wantIntent := ""
			if tc.ending == mergerecord.Merged {
				args = append(args, "--merge-commit", strings.Repeat("b", 40))
				wantIntent = first
			}
			lifecycleResult(t, f.run(args...), "merge.finish")
			lifecycleResult(t, f.run("--json", "merge", "finish", second["id"].(string), "--outcome", "refused", "--actor", "agent:loop"), "merge.finish")
			o, m, pr := observeAutomaticFixture(t, f, task, h, h["head"].(string))
			if m.Attribution != tc.attribution || m.Automatic != (wantIntent != "") || m.IntentID != wantIntent {
				t.Errorf("merge=%+v, want attribution %q and intent %q", m, tc.attribution, wantIntent)
			}
			if _, err := mergework.RecordCI(o, m.ID, pr.BaseRepository, completedCI(pr)); err != nil {
				t.Fatal(err)
			}
			conn, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if stop, err := mergerecord.ActiveStop(conn); err != nil || stop == "" {
				t.Errorf("missing red CI stop: stop=%q, err=%v", stop, err)
			}
		})
	}
}

func TestMergeAttemptRefusesConflictingEvidence(t *testing.T) {
	t.Parallel()
	f, task, h := automaticFixture(t)
	id := recordAutomaticIntent(t, f, task, h)
	commit := strings.Repeat("b", 40)
	finish := func(actor, outcome, sha string) commandExecutionResult {
		args := []string{"--json", "merge", "finish", id, "--outcome", outcome, "--actor", actor}
		if sha != "" {
			args = append(args, "--merge-commit", sha)
		}
		return f.run(args...)
	}
	before := startEventCount(t, f.workspace)
	for _, args := range [][3]string{
		{"agent:other", "merged", commit}, {"human:mark", "merged", commit},
		{"agent:loop", "merged", ""}, {"agent:loop", "merged", "bad"},
		{"agent:loop", "refused", commit}, {"agent:loop", "unknown", commit},
		{"agent:loop", "invalid", ""},
	} {
		if got := finish(args[0], args[1], args[2]); got.err == nil || startEventCount(t, f.workspace) != before {
			t.Fatalf("invalid ending changed ledger: %+v", got)
		}
	}
	// Reusing an attempt key with a changed actor is a conflict, even if
	// that actor could otherwise record a fresh attempt.
	got := f.run("--json", "merge", "record", task, "--handoff", h["id"].(string), "--head", h["head"].(string), "--actor", "agent:other", "--attempt", "attempt")
	if got.err == nil || startEventCount(t, f.workspace) != before {
		t.Fatalf("conflicting retry changed ledger: %+v", got)
	}
	lifecycleResult(t, finish("agent:loop", "merged", commit), "merge.finish")
	before = startEventCount(t, f.workspace)
	for _, args := range [][3]string{
		{"agent:loop", "merged", strings.Repeat("c", 40)},
		{"agent:loop", "refused", ""}, {"agent:loop", "unknown", ""},
	} {
		if got := finish(args[0], args[1], args[2]); got.err == nil || startEventCount(t, f.workspace) != before {
			t.Fatalf("changed ending changed ledger: %+v", got)
		}
	}
}
