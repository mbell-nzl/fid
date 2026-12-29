package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func ciFailureArgs(task string, h map[string]any, actor, check, attempt, link string) []string {
	return []string{"--json", "rework", "ci-failure", task, "--handoff", h["id"].(string), "--head", h["head"].(string),
		"--check", check, "--run", "123", "--attempt", attempt, "--url", link, "--actor", actor}
}

const ciRunLink = "https://github.com/mbell-nzl/fid/actions/runs/123/job/456"

func TestCIFailureReturnRefusesWrongEvidenceAndActiveReview(t *testing.T) {
	t.Parallel()
	f, task := mergePolicyFixture(t, "assured")
	shown := commandResultFields(t, f, "show", task)
	h := shown["handoff"].(map[string]any)
	for _, tc := range []struct{ name, flag, value, code, reason string }{
		{"stale hand-off", "--handoff", "HOF-aaaaaa", "transition-not-permitted", "latest hand-off"},
		{"wrong head", "--head", strings.Repeat("a", 40), "transition-not-permitted", "exact head"},
		{"optional check", "--check", "optional", "transition-not-permitted", "required GitHub check"},
		{"another repo", "--url", "https://github.com/mbell-nzl/other/actions/runs/123/job/456", "transition-not-permitted", "repository"},
		{"another run", "--url", "https://github.com/mbell-nzl/fid/actions/runs/124", "transition-not-permitted", "repository"},
		{"bad attempt", "--attempt", "0", "invalid-argument", "attempt"},
		{"service actor", "--actor", "service:ci", "authority-denied", "service:ci"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := ciFailureArgs(task, h, "human:mark", "quality", "1", ciRunLink)
			for i := range args {
				if args[i] == tc.flag {
					args[i+1] = tc.value
					break
				}
			}
			assertCIReturnRefused(t, f, args, tc.code, tc.reason)
		})
	}
	// A worktree policy edit cannot make an optional check required.
	path := filepath.Join(f.workspace, ".fid.toml")
	raw := string(readWorkspaceFixtureFile(t, path))
	writeBackupTestFile(t, path, strings.Replace(raw, "['quality']", "['optional']", 1))
	assertCIReturnRefused(t, f, ciFailureArgs(task, h, "agent:loop", "optional", "1", ciRunLink), "transition-not-permitted", "required GitHub check")
	runGitForTest(t, f.workspace, "restore", ".fid.toml")

	builder := f.workspace
	f.workspace = gittest.AddWorktree(t, builder)
	review := commandResultFields(t, f, "next", "--claim", "--actor", "agent:reviewer", "--model", "claude/opus-5.5")
	if review["kind"] != "review" {
		t.Fatalf("review claim = %v", review)
	}
	f.workspace = builder
	assertCIReturnRefused(t, f, ciFailureArgs(task, h, "agent:loop", "quality", "1", ciRunLink), "transition-not-permitted", "review is under way")
	if state, _ := taskState(t, f, task); state != "in_review" {
		t.Fatalf("refused return changed task to %s", state)
	}
	f.workspace = review["worktree"].(string)
	input := reviewInput()
	input["reviewer"].(map[string]any)["actor"] = "agent:reviewer"
	input["reviewer"].(map[string]any)["model"] = "claude/opus-5.5"
	lifecycleResult(t, recordReviewTask(t, f, input, "review-ended", "agent:reviewer", task), "review.record")
	f.workspace = builder
	result, _ := lifecycleResult(t, f.run(ciFailureArgs(task, h, "agent:loop", "quality", "1", ciRunLink)...), "rework.ci-failure")
	if result["returned"] != true {
		t.Fatalf("ended review still blocked CI return: %v", result)
	}
}

func TestCIFailureReturnIgnoresSupersededReviewClaim(t *testing.T) {
	t.Parallel()
	f, task := mergePolicyFixture(t, "assured")
	old := commandResultFields(t, f, "show", task)["handoff"].(map[string]any)
	now := f.clock()
	f.clock = func() time.Time { return now }
	builder := f.workspace
	f.workspace = gittest.AddWorktree(t, builder)
	review := commandResultFields(t, f, "next", "--claim", "--actor", "agent:reviewer", "--model", "claude/opus-5.5")
	if review["kind"] != "review" || review["review"].(map[string]any)["stream"] != "primary" {
		t.Fatalf("primary review claim = %v", review)
	}
	claim := review["hold"].(map[string]any)["id"].(string)
	lifecycleResult(t, f.run("--json", "heartbeat", "--hold", claim, "--actor", "agent:reviewer"), "hold.heartbeat")

	// A couriered separate review sends the task back while the primary
	// reservation is still unexpired. The builder changes the hand-off.
	f.workspace = builder
	input := changesInput("separate")
	input["reviewer"].(map[string]any)["actor"] = "agent:separate"
	lifecycleResult(t, recordReviewTask(t, f, input, "separate-changes", "human:courier", task), "review.record")
	rework := commandResultFields(t, f, "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol")
	if rework["kind"] != "rework" {
		t.Fatalf("separate review did not return builder: %v", rework)
	}
	writeBackupTestFile(t, filepath.Join(builder, "notes.md"), "Address separate review\n")
	runGitForTest(t, builder, "add", "notes.md")
	runGitForTest(t, builder, "commit", "-m", "Address review")
	now = now.Add(time.Minute)
	reviewHandoffTask(t, f, "new-head", task)
	current := commandResultFields(t, f, "show", task)["handoff"].(map[string]any)
	if current["id"] == old["id"] || current["head"] == old["head"] {
		t.Fatalf("need a new hand-off and head: %v and %v", old, current)
	}

	result, _ := lifecycleResult(t, f.run(ciFailureArgs(task, current, "agent:loop", "quality", "1", ciRunLink)...), "rework.ci-failure")
	if result["returned"] != true {
		t.Fatalf("superseded review blocked CI return: %v", result)
	}
	if _, err := journal.RebuildWorkspace(builder, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
	next := commandResultFields(t, f, "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol")
	if next["kind"] != "rework" || next["ci_failure"].(map[string]any)["handoff_id"] != current["id"] {
		t.Fatalf("CI return did not survive replay with the new hand-off: %v", next)
	}
}

func assertCIReturnRefused(t *testing.T, f *statusFixture, args []string, code, reason string) {
	t.Helper()
	before := startEventCount(t, f.workspace)
	got := f.run(args...)
	assertJSONFailureCode(t, got.stderr, "rework.ci-failure", code)
	if got.err == nil || !strings.Contains(got.stderr, reason) || startEventCount(t, f.workspace) != before {
		t.Fatalf("CI return refusal %v: %+v", args, got)
	}
}

func TestCIFailureReturnRefusesRecordedOrUnresolvedMerge(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"observed merge", "pending intent", "confirmed intent", "refused intent"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			f, task, h := automaticFixture(t)
			reason := "an automatic merge may already have landed"
			switch state {
			case "observed merge":
				observeAutomaticFixture(t, f, task, h, h["head"].(string))
				reason = "a merge is already recorded"
			case "pending intent":
				recordAutomaticIntent(t, f, task, h)
			case "confirmed intent":
				confirmAutomaticIntent(t, f, task, h)
			case "refused intent":
				id := recordAutomaticIntent(t, f, task, h)
				lifecycleResult(t, f.run("--json", "merge", "finish", id, "--outcome", "refused", "--actor", "agent:loop"), "merge.finish")
			}
			args := ciFailureArgs(task, h, "agent:loop", "quality", "1", ciRunLink)
			if state == "refused intent" {
				result, _ := lifecycleResult(t, f.run(args...), "rework.ci-failure")
				if result["returned"] != true {
					t.Fatalf("a definite refusal blocked CI rework: %v", result)
				}
			} else {
				assertCIReturnRefused(t, f, args, "transition-not-permitted", reason)
			}
		})
	}
}

func TestCIFailureReturnsConsumeReworkCapOnce(t *testing.T) {
	t.Parallel()
	f, task := mergePolicyFixture(t, "assured", func(raw string) string {
		return strings.Replace(raw, "[lanes.assured]", "[lanes.assured]\nrework_cap=1", 1)
	})
	h := commandResultFields(t, f, "show", task)["handoff"].(map[string]any)
	args := ciFailureArgs(task, h, "human:mark", "quality", "1", ciRunLink)
	first, event := lifecycleResult(t, f.run(args...), "rework.ci-failure")
	if first["returned"] != true || event == nil {
		t.Fatal(first)
	}
	assertCIReturnRefused(t, f, ciFailureArgs(task, h, "agent:loop", "quality", "2", ciRunLink), "transition-not-permitted", "kept hand-off reservation")
	before := startEventCount(t, f.workspace)
	retry, event := lifecycleResult(t, f.run(args...), "rework.ci-failure")
	if retry["returned"] != false || retry["id"] != first["id"] || event != nil || startEventCount(t, f.workspace) != before {
		t.Fatalf("retry recorded a second return: %v", retry)
	}
	taken := commandResultFields(t, f, "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol")
	if taken["kind"] != "rework" || taken["ci_failure"] == nil {
		t.Fatalf("the first return must fit cap 1: %v", taken)
	}
	reviewHandoffTask(t, f, "unchanged-handoff", task)
	second := commandResultFields(t, f, "show", task)["handoff"].(map[string]any)
	if second["id"] == h["id"] || second["head"] != h["head"] {
		t.Fatalf("need distinct hand-offs of the same head: %v and %v", h, second)
	}
	assertCIReturnRefused(t, f, args, "transition-not-permitted", "latest hand-off")
	before = startEventCount(t, f.workspace)
	repeat, event := lifecycleResult(t, f.run(ciFailureArgs(task, second, "agent:loop", "quality", "1", ciRunLink)...), "rework.ci-failure")
	if repeat["returned"] != false || repeat["id"] != first["id"] || event != nil || startEventCount(t, f.workspace) != before {
		t.Fatalf("same observed run was charged to new hand-off: %v", repeat)
	}
	result, _ := lifecycleResult(t, f.run(ciFailureArgs(task, second, "agent:loop", "quality", "2", "https://github.com/mbell-nzl/fid/actions/runs/123/attempts/2")...), "rework.ci-failure")
	if result["returned"] != true || result["id"] == first["id"] {
		t.Fatalf("fresh failed attempt did not return: %v", result)
	}
	if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
		t.Fatal(err)
	}
	capped := commandResultFields(t, f, "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol")
	if capped["kind"] != "none" || capped["waiting"].(map[string]any)["kind"] != "rework-cap" {
		t.Fatalf("second CI return did not stop at cap: %v", capped)
	}
	item := selectionItem(t, f, "rework-cap")
	if !strings.Contains(fmt.Sprint(item), "rework count 2, 2 from CI, cap 1") {
		t.Fatalf("CI failures not counted truthfully: %v", item)
	}
	lifecycleResult(t, f.run("--json", "rework", "allow", task, "--rounds", "1", "--actor", "human:mark", "--reason", "Fix the failed retry"), "task.rework-allow")
	resumed := commandResultFields(t, f, "next")
	if resumed["kind"] != "rework" || resumed["ci_failure"].(map[string]any)["attempt"] != float64(2) || !strings.Contains(fmt.Sprint(resumed["rework_allowance"]), "Fix the failed retry") {
		t.Fatalf("allowed return lacks failure or guidance: %v", resumed)
	}
}

func TestCIFailureAndReviewChangesShareReworkCap(t *testing.T) {
	t.Parallel()
	f, task := mergePolicyFixture(t, "assured", func(raw string) string {
		return strings.Replace(raw, "[lanes.assured]", "[lanes.assured]\nrework_cap=1", 1)
	})
	h := commandResultFields(t, f, "show", task)["handoff"].(map[string]any)
	lifecycleResult(t, f.run(ciFailureArgs(task, h, "agent:loop", "quality", "1", ciRunLink)...), "rework.ci-failure")
	taken := commandResultFields(t, f, "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol")
	if taken["kind"] != "rework" || taken["ci_failure"] == nil {
		t.Fatal(taken)
	}
	writeBackupTestFile(t, filepath.Join(f.workspace, "notes.md"), "Fix red CI\n")
	runGitForTest(t, f.workspace, "add", "notes.md")
	runGitForTest(t, f.workspace, "commit", "-m", "Fix CI")
	reviewHandoffTask(t, f, "new-head", task)
	lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "review-found-gap", "human:courier", task), "review.record")
	capped := commandResultFields(t, f, "next")
	if capped["kind"] != "none" || capped["waiting"].(map[string]any)["kind"] != "rework-cap" {
		t.Fatalf("CI and review changes did not share a cap: %v", capped)
	}
	if item := selectionItem(t, f, "rework-cap"); !strings.Contains(fmt.Sprint(item), "rework count 2, 1 from CI, cap 1") {
		t.Fatalf("mixed cap count = %v", item)
	}
	lifecycleResult(t, f.run("--json", "rework", "allow", task, "--rounds", "1", "--actor", "human:mark", "--reason", "Address the review finding"), "task.rework-allow")
	for _, args := range [][]string{
		{"next"},
		{"next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"},
	} {
		result := commandResultFields(t, f, args...)
		if result["kind"] != "rework" {
			t.Fatalf("%v did not serve allowed review rework: %v", args, result)
		}
		if _, exists := result["ci_failure"]; exists {
			t.Errorf("%v served stale CI guidance after new hand-off: %v", args, result)
		}
	}
}

func TestCIFailureReturnAcceptsDocumentedJobLinkAndUpgradesProjection(t *testing.T) {
	t.Parallel()
	f, task := mergePolicyFixture(t, "assured")
	h := commandResultFields(t, f, "show", task)["handoff"].(map[string]any)
	startSQL(t, f, `DROP TABLE ci_rework_returns; UPDATE schema_migrations SET version=56; UPDATE projection_meta SET projection_schema_version=39`)
	link := "https://github.com/mbell-nzl/fid/runs/123/jobs/456?check_suite_focus=true#step:3:1"
	result, _ := lifecycleResult(t, f.run(ciFailureArgs(task, h, "human:mark", "quality", "1", link)...), "rework.ci-failure")
	if result["returned"] != true {
		t.Fatalf("CI return after upgrade = %v", result)
	}
	next := commandResultFields(t, f, "next")
	if next["kind"] != "rework" || next["ci_failure"].(map[string]any)["url"] != link {
		t.Fatalf("legacy job link lost after upgrade: %v", next)
	}
}

func TestCIFailureReturnJournalAdmission(t *testing.T) {
	t.Parallel()
	f, task := mergePolicyFixture(t, "assured")
	conn, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer closeCommandDB(t, conn)
	h, err := reviewrecord.LatestHandoff(conn, task)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := policy.Load(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	now := f.clock().UTC().Truncate(time.Second)
	valid := mergerecord.CIReturn{CIFailure: mergerecord.CIFailure{HandoffID: h.ID, Head: h.Head, Check: "quality", RunID: 123, Attempt: 1, URL: ciRunLink},
		ID: "CFR-abcdef", TaskID: task, Actor: "agent:loop", At: now.Format(time.RFC3339), Policy: loaded.Effective, Source: loaded.Source}
	before := readAllPolicyJournal(t, f.workspace)
	err = journal.WithLock(f.workspace, journal.LockOwner{Command: "CI return test"}, func(lock *journal.WriteLock) error {
		for _, tc := range []struct {
			name   string
			edit   func(*mergerecord.CIReturn)
			mutate func([]journal.Effect) []journal.Effect
		}{
			{name: "wrong head", edit: func(r *mergerecord.CIReturn) { r.Head = strings.Repeat("f", 40) }},
			{name: "non-required check", edit: func(r *mergerecord.CIReturn) { r.Check = "optional" }},
			{name: "wrong actor", edit: func(r *mergerecord.CIReturn) { r.Actor = "human:mark" }},
			{name: "untrusted source", edit: func(r *mergerecord.CIReturn) { r.Source.Ref = "task" }},
			{name: "split return", mutate: func(e []journal.Effect) []journal.Effect { return e[:2] }},
			{name: "wrong revision", mutate: func(e []journal.Effect) []journal.Effect { e[1].Values["revision"] = 99; return e }},
			{name: "valid"},
		} {
			record := valid
			if tc.edit != nil {
				tc.edit(&record)
			}
			effects, err := journal.CIReturnEffects(conn, h.HoldID, record, now)
			if err != nil {
				return err
			}
			if tc.mutate != nil {
				effects = tc.mutate(effects)
			}
			event := journal.Event{EventSchema: 2, EventType: "task.ci-failed", CommandName: "rework.ci-failure", OccurredAt: now,
				ActorV2:   journal.EventActor{ActorType: "agent", ActorID: "loop", Producer: "fid-standalone", ProvenanceRef: "test"},
				Aggregate: journal.Aggregate{ID: valid.ID, Type: "ci-rework", Sequence: 1}, Effects: effects}
			_, err = journal.CommitEvent(lock, conn, event)
			if tc.name == "valid" {
				return err
			}
			if err == nil || readAllPolicyJournal(t, f.workspace) != before {
				t.Fatalf("%s: malformed return appended: %v", tc.name, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	next := commandResultFields(t, f, "next")
	if next["kind"] != "rework" || next["ci_failure"] == nil {
		t.Fatalf("valid return could not be replayed: %v", next)
	}
}
