package journal

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
)

// Probe the record boundary directly as well as through journal admission.
// Each case changes one attested fact, without relying on a CLI refusal or
// the generic Event grammar to reject an otherwise malformed record.
func TestEpicRunRecordAdmission(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		mutate     func(*epicrun.Record)
	}{
		{"valid", "", func(*epicrun.Record) {}},
		{"missing run", "identity", func(r *epicrun.Record) { r.ID = "" }},
		{"missing epic", "identity", func(r *epicrun.Record) { r.EpicID = ""; r.Branch = "epic/" }},
		{"unknown epic", "no rows", func(r *epicrun.Record) { r.EpicID = "FID-unknown"; r.Branch = "epic/FID-unknown" }},
		{"wrong branch", "identity", func(r *epicrun.Record) { r.Branch = "main" }},
		{"installation confirmation", "confirmation", func(r *epicrun.Record) { r.InstallIndependent = false }},
		{"agent", "identity", func(r *epicrun.Record) { r.Actor = "agent:builder" }},
		{"blank reason", "identity", func(r *epicrun.Record) { r.Reason = " \t" }},
		{"not remote ref", "identity", func(r *epicrun.Record) { r.Base.Ref = "main" }},
		{"empty remote ref", "identity", func(r *epicrun.Record) { r.Base.Ref = "origin/" }},
		{"remote symbolic ref", "identity", func(r *epicrun.Record) { r.Base.Ref = "origin/HEAD"; r.CI[0].HeadBranch = "HEAD" }},
		{"invalid repository", "invalid pre-approval repository", func(r *epicrun.Record) { r.Repository = "practice" }},
		{"zero repository identity", "invalid pre-approval repository", func(r *epicrun.Record) {
			r.Repository = "/"
			r.CI[0].URL = "https://github.com///actions/runs/1"
		}},
		{"noncanonical repository", "invalid pre-approval repository", func(r *epicrun.Record) { r.Repository = "owner/practice.git" }},
		{"invalid protected pattern", "invalid", func(r *epicrun.Record) { r.ProtectedPaths = []string{".fid.toml", "../outside"} }},
		{"unprotected policy", "must protect .fid.toml", func(r *epicrun.Record) { r.ProtectedPaths = []string{"internal/**"} }},
		{"no green CI", "CI is not green", func(r *epicrun.Record) { r.CI = nil }},
		{"no snapshot", "full current plan", func(r *epicrun.Record) { r.Plan.Snapshot = nil }},
		{"no documents", "full current plan", func(r *epicrun.Record) { r.Plan.Snapshot.Documents = nil }},
		{"wrong cancelled tasks", "full current plan", func(r *epicrun.Record) { r.Cancelled = []string{"FID-a"} }},
		{"wrong documents commit", "documents differ from starting commit", func(r *epicrun.Record) { r.Plan.Snapshot.Documents.Commit = strings.Repeat("b", 40) }},
		{"missing document", "requires all linked plan documents", func(r *epicrun.Record) {
			r.Plan.Snapshot.Documents.Files[0].Missing = true
			r.Plan.Snapshot.Documents.Files[0].Digest = ""
		}},
		{"omitted recipe", "invalid plan document attestation", func(r *epicrun.Record) { r.Plan.Snapshot.Documents.Files = []epicplan.Document{} }},
		{"different plan", "differs from the current plan", func(r *epicrun.Record) { r.Plan.Snapshot.Validations[0].Claim = "Other claim" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prefix, r := preApprovalAdmissionFixture(t, "docs/review.md")
			workspace := newAdmissionWorkspace(t, prefix, "commit")
			q := openReplayDB(t, filepath.Join(config.LedgerDir(workspace.root), "fid.sqlite"))
			defer closeProjectDB(t, q)
			tc.mutate(&r)
			if tc.name == "wrong documents commit" || tc.name == "missing document" {
				// Keep the digest consistent with the invalid attestation so
				// a generic binding mismatch cannot mask the specific guard.
				var err error
				r.Plan, err = epicplan.BoundRunDocuments(q, r.EpicID, r.Plan, r.Plan.Snapshot.Documents)
				if err != nil {
					t.Fatal(err)
				}
			}
			err := epicrun.Admit(q, r)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("record admission = %v; want %q", err, tc.want)
			}
		})
	}
}

func TestEpicRunAdmissionWhileRunOpen(t *testing.T) {
	t.Parallel()
	prefix, r := preApprovalAdmissionFixture(t)
	prefix = append(prefix, preApprovalEvent(r))
	r.ID = "EPR-second"
	event := preApprovalEvent(r)
	event.EventID = "EVT-20261110-000008"
	event.Aggregate.Sequence = 3
	for _, mode := range admissionModes(event) {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			workspace := newAdmissionWorkspace(t, prefix, mode)
			if err := workspace.admit(t, mode, event); err == nil || !strings.Contains(err.Error(), "open epic run already exists") {
				t.Fatalf("admission of a second run = %v", err)
			}
		})
	}
}

func TestEpicRunEventIdentity(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		mutate     func(*Event, *epicrun.Record)
	}{
		{"wrong command", "invalid epic run Event envelope", func(e *Event, _ *epicrun.Record) { e.CommandName = "other.command" }},
		{"wrong run ID", "record differs from Event", func(_ *Event, r *epicrun.Record) { r.ID = "EPR-other" }},
		{"wrong epic column", "record differs from Event", func(e *Event, _ *epicrun.Record) { e.Effects[0].Values["epic_id"] = "FID-other" }},
		{"wrong aggregate", "record differs from Event", func(e *Event, _ *epicrun.Record) { e.Aggregate.ID = "FID-other" }},
		{"wrong actor", "record differs from Event", func(_ *Event, r *epicrun.Record) { r.Actor = "human:other" }},
		{"wrong time", "record differs from Event", func(_ *Event, r *epicrun.Record) { r.At = admissionStamp(61) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prefix, r := preApprovalAdmissionFixture(t)
			event := preApprovalEvent(r)
			tc.mutate(&event, &r)
			event.Effects[0].Values["record_json"] = epicChangeJSON(r)
			// Direct projection admission preserves the forged envelope exactly.
			workspace := newAdmissionWorkspace(t, prefix, "dry-run")
			if err := workspace.admit(t, "dry-run", event); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("event admission = %v; want %q", err, tc.want)
			}
		})
	}
}

// The family validator is the second boundary after Event grammar. Probe it
// directly for the defensive conditions that grammar also rejects.
func TestEpicRunFamilyEnvelope(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		mutate     func(*Event)
	}{
		{"repository", "invalid epic run Event envelope", func(e *Event) { e.Repository = &Repository{} }},
		{"retry key", "invalid epic run Event envelope", func(e *Event) { e.Idempotency = &EventIdempotency{} }},
		{"extra effect", "invalid epic run Event envelope", func(e *Event) { e.Effects = append(e.Effects, e.Effects[0]) }},
		{"bad effect key", "incomplete primary key", func(e *Event) { e.Effects[0].PK["other"] = "EPR-other" }},
		{"invalid record JSON", "invalid", func(e *Event) { e.Effects[0].Values["record_json"] = "{" }},
		{"invalid record field type", "cannot unmarshal", func(e *Event) { e.Effects[0].Values["record_json"] = `{"id":1}` }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prefix, r := preApprovalAdmissionFixture(t)
			workspace := newAdmissionWorkspace(t, prefix, "commit")
			q := openReplayDB(t, filepath.Join(config.LedgerDir(workspace.root), "fid.sqlite"))
			defer closeProjectDB(t, q)
			tx, err := q.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			event := preApprovalEvent(r)
			if err := validateEpicRun(tx, event); err != nil {
				t.Fatalf("valid event: %v", err)
			}
			tc.mutate(&event)
			if err := validateEpicRun(tx, event); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid envelope: %v; want %q", err, tc.want)
			}
		})
	}
}

func TestEpicRunWithdrawalFamilyBinding(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		mutate     func(*Event, *epicrun.Withdrawal)
	}{
		{"invalid record field type", "cannot unmarshal", func(*Event, *epicrun.Withdrawal) {}},
		{"wrong key", "record differs from Event", func(e *Event, _ *epicrun.Withdrawal) { e.Effects[0].PK["epic_run_id"] = "EPR-other" }},
		{"wrong epic", "record differs from Event", func(_ *Event, w *epicrun.Withdrawal) { w.EpicID = "FID-other" }},
		{"wrong actor", "record differs from Event", func(_ *Event, w *epicrun.Withdrawal) { w.Actor = "human:other" }},
		{"wrong time", "record differs from Event", func(_ *Event, w *epicrun.Withdrawal) { w.At = admissionStamp(61) }},
		{"agent", "record differs from Event", func(e *Event, w *epicrun.Withdrawal) {
			e.ActorV2.ActorType, e.ActorV2.ActorID, w.Actor = "agent", "builder", "agent:builder"
		}},
		{"blank reason", "record differs from Event", func(_ *Event, w *epicrun.Withdrawal) { w.Reason = " \t" }},
		{"other epic and aggregate", "requires the open epic run", func(e *Event, w *epicrun.Withdrawal) { e.Aggregate.ID, w.EpicID = "FID-other", "FID-other" }},
		{"other run and key", "requires the open epic run", func(e *Event, w *epicrun.Withdrawal) {
			e.Effects[0].PK["epic_run_id"], w.RunID = "EPR-other", "EPR-other"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prefix, r := preApprovalAdmissionFixture(t)
			workspace := newAdmissionWorkspace(t, append(prefix, preApprovalEvent(r)), "commit")
			q := openReplayDB(t, filepath.Join(config.LedgerDir(workspace.root), "fid.sqlite"))
			defer closeProjectDB(t, q)
			tx, err := q.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			w := epicrun.Withdrawal{RunID: r.ID, EpicID: r.EpicID, Actor: "human:mark", Reason: "Stop work", At: admissionStamp(60)}
			event := admissionEvent("EVT-20261110-000008", "epic.withdraw", "epic", r.EpicID, 3, Effect{Op: "insert", Table: "epic_run_withdrawals", PK: map[string]any{"epic_run_id": r.ID}, Values: map[string]any{"record_json": epicChangeJSON(w)}})
			event.CommandName = event.EventType
			if err := validateEpicRun(tx, event); err != nil {
				t.Fatalf("valid withdrawal: %v", err)
			}
			tc.mutate(&event, &w)
			event.Effects[0].Values["record_json"] = epicChangeJSON(w)
			if tc.name == "invalid record field type" {
				event.Effects[0].Values["record_json"] = `{"run_id":1}`
			}
			if err := validateEpicRun(tx, event); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid withdrawal: %v; want %q", err, tc.want)
			}
		})
	}
}

func TestEpicRunRecordAdmissionPlanState(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, sql, want string }{
		{"completed", "UPDATE issues SET status='done' WHERE id='FID-e'", "open epic"},
		{"cancelled", "UPDATE issues SET status='cancelled' WHERE id='FID-e'", "open epic"},
		{"prioritised", "UPDATE epic_metadata SET scheduling='prioritised' WHERE issue_id='FID-e'", "sequential epic"},
		{"after landing only", "UPDATE epic_validation_changes SET after_landing='Needs installation' WHERE epic_id='FID-e'", "validation due before landing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prefix, r := preApprovalAdmissionFixture(t)
			workspace := newAdmissionWorkspace(t, prefix, "commit")
			q := openReplayDB(t, filepath.Join(config.LedgerDir(workspace.root), "fid.sqlite"))
			defer closeProjectDB(t, q)
			tx, err := q.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			if _, err := tx.Exec(tc.sql); err != nil {
				t.Fatal(err)
			}
			binding, err := epicplan.FullBinding(tx, r.EpicID)
			if err != nil {
				t.Fatal(err)
			}
			r.Plan, err = epicplan.BoundRunDocuments(tx, r.EpicID, binding, r.Plan.Snapshot.Documents)
			if err != nil {
				t.Fatal(err)
			}
			if err := epicrun.Admit(tx, r); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("record with inadmissible plan: %v; want %q", err, tc.want)
			}
		})
	}
}

func TestEpicRunEventGrammar(t *testing.T) {
	t.Parallel()
	for _, family := range []string{"epic.pre-approve", "epic.withdraw"} {
		t.Run(family, func(t *testing.T) {
			t.Parallel()
			_, r := preApprovalAdmissionFixture(t)
			event := preApprovalEvent(r)
			if family == "epic.withdraw" {
				w := epicrun.Withdrawal{RunID: r.ID, EpicID: r.EpicID, Actor: r.Actor, Reason: "Stop", At: r.At}
				event.EventType, event.CommandName = family, family
				event.Effects = []Effect{{Op: "insert", Table: "epic_run_withdrawals", PK: map[string]any{"epic_run_id": r.ID}, Values: map[string]any{"record_json": epicChangeJSON(w)}}}
			}
			if err := validateFamilyShape(event); err != nil {
				t.Fatalf("valid family grammar: %v", err)
			}
			agent := event
			agent.ActorV2 = stateAgent
			if err := validateFamilyShape(agent); err == nil || !strings.Contains(err.Error(), "actor not admitted") {
				t.Fatalf("agent Event family grammar: %v", err)
			}
			missing := event
			missing.Effects = []Effect{}
			if err := validateFamilyShape(missing); err == nil {
				t.Fatal("Event family grammar accepted a missing effect")
			}
			if err := validateCurrentStages(missing, retainedCurrentRules[family]); err == nil {
				t.Fatal("Event family stage accepted a missing effect")
			}
			unrelated := event
			unrelated.Effects = append([]Effect{}, event.Effects...)
			unrelated.Effects[0].Table = "issues"
			if err := validateFamilyShape(unrelated); err == nil {
				t.Fatal("Event family grammar accepted an unrelated effect")
			}
			wrongAggregate := event
			wrongAggregate.Aggregate.Type = "task"
			if err := validateFamilyShape(wrongAggregate); err == nil {
				t.Fatal("Event family grammar accepted a task aggregate")
			}
		})
	}
}

func TestEpicRunWithdrawalWithoutOpenRun(t *testing.T) {
	t.Parallel()
	prefix, r := preApprovalAdmissionFixture(t)
	w := epicrun.Withdrawal{RunID: r.ID, EpicID: r.EpicID, Actor: r.Actor, Reason: "Stop", At: r.At}
	event := admissionEvent("EVT-20261110-000007", "epic.withdraw", "epic", r.EpicID, 2, Effect{Op: "insert", Table: "epic_run_withdrawals", PK: map[string]any{"epic_run_id": r.ID}, Values: map[string]any{"record_json": epicChangeJSON(w)}})
	event.CommandName = event.EventType
	for _, mode := range []string{"commit", "dry-run", "replay", "catch-up"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			workspace := newAdmissionWorkspace(t, prefix, mode)
			if err := workspace.admit(t, mode, event); err == nil || !strings.Contains(err.Error(), "requires the open epic run") {
				t.Fatalf("withdrawal with no open run: %v", err)
			}
		})
	}
}
