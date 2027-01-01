//go:build fid_epic_rehearsal

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicwork"
	"github.com/mbell-nzl/fid/internal/journal"
)

func TestPreApprovalRehearsalLandingValidationAdmission(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, func(f *statusFixture, epic, _ string) {
		commitPlanDocument(t, f, "recipe.md", "Inspect the combined epic.")
		for _, args := range [][]string{
			{"--claim", "First check", "--verifier", "check:unit"},
			{"--claim", "Second check", "--verifier", "check:unit"},
			{"--claim", "Installed check", "--verifier", "check:unit", "--after-landing", "Needs installation"},
			{"--claim", "Follow the recipe", "--verifier", "human", "--recipe", "recipe.md"},
			{"--claim", "Inspect installation", "--verifier", "human", "--recipe", "recipe.md", "--after-landing", "Needs installation"},
		} {
			lifecycleResult(t, f.run(append([]string{"--json", "epic", "validation", "add", epic, "--actor", "human:mark", "--idempotency-key", args[1]}, args...)...), "epic.validation.add")
		}
	})
	recordEpicHistoryMerge(t, m)
	// Renew the plan for the already built task so the events are bound
	// to a new approval, with the original one still in the journal.
	oldApproval := m.request.Target.RunID
	addPlanCriterion(t, m.f, m.task, "Confirmed additional criterion", 1)
	reapproved := runPreApproval(m.f, preApprovalRunner(t, m.f, "success"), "human:mark", m.epic, "yes current\n"+m.epic+"\n", true, true)
	if reapproved.err != nil {
		t.Fatalf("reapproval: %#v", reapproved)
	}
	o := reviewRunOptions(m.f, m.epic)
	verifyProjection := landingValidationProjection(t, m)
	o.IdempotencyKey = "verify-admission"
	result, err := epicwork.Verify(context.Background(), o)
	if err != nil || len(result.Checks) != 2 || result.Landing == nil || result.Landing.ApprovalID == oldApproval {
		t.Fatalf("verify: %+v %v", result, err)
	}
	verify := mustReadLastJournalEvent(t, m.f.workspace)
	assertLandingVerifyAdmission(t, verifyProjection, verify, m.request.Head, oldApproval)

	passProjection := landingValidationProjection(t, m)
	lifecycleResult(t, m.f.runWithEpicTerminals("--json", "epic", "validation", "pass", m.epic, "V5", "--actor", "human:mark", "--reason", "Followed the recipe", "--idempotency-key", "pass-admission"), "epic.validation.pass")
	pass := mustReadLastJournalEvent(t, m.f.workspace)
	assertLandingPassAdmission(t, passProjection, pass, m.request.Head, oldApproval)

	// An otherwise valid plan edit cannot carry landing evidence in its
	// keyed response. Exercise admission against the original pre-write state.
	addProjection := landingValidationProjection(t, m)
	lifecycleResult(t, m.f.run("--json", "epic", "validation", "add", m.epic, "--claim", "Another review", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "another-review"), "epic.validation.add")
	add := mustReadLastJournalEvent(t, m.f.workspace)
	if err := journal.DryRunProjectEvent(addProjection, add); err != nil {
		t.Fatalf("valid validation add refused: %v", err)
	}
	changed := changeLandingValidationEvent(t, addProjection, add, nil, func(r *epicplan.Result) {
		r.Landing = result.Landing
	})
	if err := journal.DryRunProjectEvent(addProjection, changed); err == nil || !strings.Contains(err.Error(), "landing binding requires a validation result") {
		t.Errorf("validation add with landing binding in reply: %v", err)
	}
}

func TestPreApprovalRehearsalLandingValidationRequiresAllTasks(t *testing.T) {
	t.Parallel()
	var secondTask string
	m := newEpicPermitFixtureWithSetup(t, "human:mark", "assured", "work.go", true, true, true, nil, func(f *statusFixture, epic, _ string) {
		created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--epic", epic, "--sequence", "2", "--title", "Second work", "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "second-task"), "issue.create")
		secondTask = created["issue"].(map[string]any)["id"].(string)
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Check the combined work", "--verifier", "check:unit", "--actor", "human:mark", "--idempotency-key", "landing-check"), "epic.validation.add")
	})
	firstHead := recordEpicHistoryMerge(t, m)
	assertEpicTaskState(t, m.f.workspace, m.task, "in_epic")
	shown, _ := lifecycleResult(t, m.f.run("--json", "show", secondTask), "issue.show")
	if shown["issue"].(map[string]any)["status"] != "todo" {
		t.Fatalf("second planned task should still be unstarted: %v", shown)
	}
	verify := []string{"--json", "epic", "validation", "verify", m.epic, "--actor", "agent:loop", "--idempotency-key", "verify-whole-epic"}
	pass := []string{"--json", "epic", "validation", "pass", m.epic, "V1", "--actor", "human:mark", "--reason", "Reviewed the combined work", "--idempotency-key", "pass-whole-epic"}
	for _, args := range [][]string{verify, pass} {
		before := startEventCount(t, m.f.workspace)
		result := m.f.runWithEpicTerminals(args...)
		if result.err == nil || !strings.Contains(result.stderr, "landing evidence requires all planned tasks in the epic") ||
			startEventCount(t, m.f.workspace) != before {
			t.Errorf("%s admitted evidence with an unstarted planned task: %+v", args[3], result)
		}
	}
	// Once both tasks are in the epic, the very same requests can record
	// evidence for the new tip. The refusals did not consume their keys.
	second := secondEpicMergeFixture(t, m, secondTask, firstHead, false)
	head := recordEpicHistoryMerge(t, second)
	assertEpicTaskState(t, m.f.workspace, secondTask, "in_epic")
	verified, _ := lifecycleResult(t, m.f.runWithEpicTerminals(verify...), "epic.validation.verify")
	checks := verified["checks"].([]any)
	if verified["landing"].(map[string]any)["head"] != head || len(checks) != 1 ||
		checks[0].(map[string]any)["commit"] != head || checks[0].(map[string]any)["outcome"] != "passed" {
		t.Fatalf("whole-epic check did not pass on the new tip: %v", verified)
	}
	passed, _ := lifecycleResult(t, m.f.runWithEpicTerminals(pass...), "epic.validation.pass")
	if passed["landing"].(map[string]any)["head"] != head {
		t.Fatalf("person pass did not name the new tip: %v", passed)
	}
}

// Dry-run the actual event against the projection immediately before the
// original write. The unaltered event must be admissible on that same copy.
func landingValidationProjection(t *testing.T, m *epicPermitFixture) *sql.DB {
	t.Helper()
	saved := t.TempDir()
	copyFiles(t, config.LedgerDir(m.f.workspace), saved)
	q, err := db.Open(filepath.Join(saved, config.DatabaseFileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })
	return q
}

func assertLandingPassAdmission(t *testing.T, q *sql.DB, event journal.Event, unaccounted, oldApproval string) {
	t.Helper()
	if err := journal.DryRunProjectEvent(q, event); err != nil {
		t.Fatalf("valid person pass refused: %v", err)
	}
	later := landingValidationRevision(t, q, event.Aggregate.ID, "V6")
	for _, tc := range []struct {
		name, want string
		change     func(*epicplan.Pass)
	}{
		{"unaccounted head", "accounted", func(p *epicplan.Pass) { p.Landing.Head, p.Commit = unaccounted, unaccounted }},
		{"wrong tree", "landing tree differs", func(p *epicplan.Pass) { p.Landing.Tree = strings.Repeat("d", 40) }},
		{"old approval", "approval", func(p *epicplan.Pass) { p.Landing.ApprovalID = oldApproval }},
		{"different commit", "exact head", func(p *epicplan.Pass) { p.Commit = unaccounted }},
		{"after landing", "before-landing", func(p *epicplan.Pass) { p.ValidationID, p.Generation = later.ID, later.Generation }},
		{"unapproved recipe", "approved recipe", func(p *epicplan.Pass) { p.RecipeDigest = "sha256:" + strings.Repeat("d", 64) }},
	} {
		changed := changeLandingValidationEvent(t, q, event, tc.change, nil)
		if err := journal.DryRunProjectEvent(q, changed); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("person pass with %s: want refusal %q, got %v", tc.name, tc.want, err)
		}
	}
	changed := changeLandingValidationEvent(t, q, event, nil, func(r *epicplan.Result) {
		b := *r.Landing
		b.Base = strings.Repeat("d", 40)
		r.Landing = &b
	})
	if err := journal.DryRunProjectEvent(q, changed); err == nil || !strings.Contains(err.Error(), "landing binding") {
		t.Errorf("person pass reply with different binding: %v", err)
	}
}

func assertLandingVerifyAdmission(t *testing.T, q *sql.DB, event journal.Event, unaccounted, oldApproval string) {
	t.Helper()
	if err := journal.DryRunProjectEvent(q, event); err != nil {
		t.Fatalf("valid verification refused: %v", err)
	}
	later := landingValidationRevision(t, q, event.Aggregate.ID, "V4")
	for _, tc := range []struct {
		name, want string
		change     func(*epicplan.Pass)
	}{
		{"unaccounted head", "accounted", func(p *epicplan.Pass) {
			p.Landing.Head, p.Commit, p.Check.Tree.Head = unaccounted, unaccounted, unaccounted
		}},
		{"wrong binding tree", "landing tree differs", func(p *epicplan.Pass) {
			p.Landing.Tree, p.Check.Tree.Tree = strings.Repeat("d", 40), strings.Repeat("d", 40)
		}},
		{"wrong observed tree", "did not pass on the landing tree", func(p *epicplan.Pass) { p.Check.Tree.Tree = strings.Repeat("d", 40) }},
		{"old approval", "approval", func(p *epicplan.Pass) { p.Landing.ApprovalID = oldApproval }},
		{"after landing", "before-landing", func(p *epicplan.Pass) {
			if p.ValidationID == "V3" {
				p.ValidationID, p.Generation = later.ID, later.Generation
			}
		}},
		{"mixed bindings", "landing binding", func(p *epicplan.Pass) {
			if p.ValidationID == "V3" {
				p.Landing.Base = strings.Repeat("d", 40)
			}
		}},
	} {
		changed := changeLandingValidationEvent(t, q, event, tc.change, nil)
		if err := journal.DryRunProjectEvent(q, changed); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("verify with %s: want refusal %q, got %v", tc.name, tc.want, err)
		}
	}
	changed := changeLandingValidationEvent(t, q, event, nil, func(r *epicplan.Result) {
		b := *r.Landing
		b.Base = strings.Repeat("d", 40)
		r.Landing = &b
	})
	if err := journal.DryRunProjectEvent(q, changed); err == nil || !strings.Contains(err.Error(), "landing binding") {
		t.Errorf("verify reply with different binding: %v", err)
	}
}

func landingValidationRevision(t *testing.T, q *sql.DB, epic, id string) epicplan.Validation {
	t.Helper()
	list, _, _, err := epicplan.Read(q, epic)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range list {
		if v.ID == id {
			return v
		}
	}
	t.Fatalf("validation %s missing", id)
	return epicplan.Validation{}
}

// Change the recorded passes, keeping their other representations in the
// event consistent. A reply-only change can then test the retry boundary.
func changeLandingValidationEvent(t *testing.T, q *sql.DB, event journal.Event, change func(*epicplan.Pass), changeReply func(*epicplan.Result)) journal.Event {
	t.Helper()
	changed := decodeLandingValidationJSON[journal.Event](t, encodeTestJSON(t, event))
	var passes []epicplan.Pass
	for i := range changed.Effects {
		e := &changed.Effects[i]
		if e.Table != "epic_validation_results" {
			continue
		}
		p := decodeLandingValidationJSON[epicplan.Pass](t, e.Values["record_json"].(string))
		if change != nil {
			change(&p)
		}
		v := landingValidationRevision(t, q, p.EpicID, p.ValidationID)
		e.Values["ordinal"], e.Values["generation"], e.Values["record_json"] = v.Ordinal, p.Generation, encodeTestJSON(t, p)
		passes = append(passes, p)
	}
	for i := range changed.Effects {
		e := &changed.Effects[i]
		switch e.Table {
		case "person_decisions":
			p := passes[0]
			p.ID = ""
			e.Values["binding_id"], e.Values["binding_json"] = p.ValidationID, encodeTestJSON(t, p)
		case "idempotency_results":
			r := decodeLandingValidationJSON[epicplan.Result](t, e.Values["result_json"].(string))
			if len(passes) != 0 {
				r.Landing = passes[0].Landing
			}
			if changed.EventType == "epic.validation.verify" && len(passes) != 0 {
				r.Checks = passes
			}
			if changeReply != nil {
				changeReply(&r)
			}
			e.Values["result_json"] = encodeTestJSON(t, r)
		}
	}
	return changed
}

func decodeLandingValidationJSON[T any](t *testing.T, raw string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

// The empty verification batch still attests to an admitted landing binding.
func assertEmptyLandingVerifyAdmission(t *testing.T, q *sql.DB, event journal.Event) {
	t.Helper()
	if err := journal.DryRunProjectEvent(q, event); err != nil {
		t.Fatalf("valid empty verification refused: %v", err)
	}
	changed := changeLandingValidationEvent(t, q, event, nil, func(r *epicplan.Result) {
		b := *r.Landing
		b.ApprovalID = "EPR-older"
		r.Landing = &b
	})
	if err := journal.DryRunProjectEvent(q, changed); err == nil || !strings.Contains(err.Error(), "approval") {
		t.Errorf("empty verify with old approval: %v", err)
	}
}
