package journal

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
)

func reapprovalAdmissionFixture(t *testing.T) ([]Event, epicrun.Reapproval) {
	t.Helper()
	prefix, run := preApprovalAdmissionFixture(t)
	prefix = append(prefix, preApprovalEvent(run))
	update := epicValidationEvent("update")
	update.EventID = "EVT-20261110-000008"
	update.Aggregate.Sequence = 3
	update.Effects[0].Values["claim"] = "Changed validation"
	update.Effects[0].Values["verifier"] = "review:code"
	update.Effects[0].Values["recipe"] = ""
	prefix = append(prefix, update)
	w := newAdmissionWorkspace(t, prefix, "commit")
	q := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
	defer closeProjectDB(t, q)
	plan, err := epicplan.FullBinding(q, run.EpicID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err = epicplan.BoundRunDocuments(q, run.EpicID, plan, &epicplan.Documents{Files: []epicplan.Document{}})
	if err != nil {
		t.Fatal(err)
	}
	return prefix, epicrun.Reapproval{ID: "ERA-123", RunID: run.ID, EpicID: run.EpicID, PreviousApprovalID: run.ID,
		Source: run.Base, Plan: plan, Cancelled: []string{}, ProtectedPaths: run.ProtectedPaths, CI: run.CI,
		InstallIndependent: true, Confirmations: []epicrun.TaskConfirmation{}, Actor: run.Actor, Reason: "Confirmed changes", At: admissionStamp(60)}
}

func reapprovalEvent(a epicrun.Reapproval) Event {
	e := admissionEvent("EVT-20261110-000009", "epic.reapprove", "epic", a.EpicID, 4, Effect{
		Op: "insert", Table: "epic_run_reapprovals", PK: map[string]any{"id": a.ID},
		Values: map[string]any{"epic_run_id": a.RunID, "record_json": epicChangeJSON(a)}})
	e.CommandName = "epic.pre-approve"
	return e
}

func TestEpicRunReapprovalAdmission(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		mutate func(*epicrun.Reapproval)
		want   string
	}{
		{"valid", func(*epicrun.Reapproval) {}, ""},
		{"wrong run", func(a *epicrun.Reapproval) { a.RunID = "EPR-other" }, "open epic run"},
		{"wrong predecessor", func(a *epicrun.Reapproval) { a.PreviousApprovalID = "ERA-other" }, "identity"},
		{"wrong actor", func(a *epicrun.Reapproval) { a.Actor = "human:other" }, "differs from Event"},
		{"wrong default", func(a *epicrun.Reapproval) { a.Source.Ref = "origin/other" }, "identity"},
		{"unprotected policy", func(a *epicrun.Reapproval) { a.ProtectedPaths = []string{"internal/**"} }, ".fid.toml"},
		{"missing installation confirmation", func(a *epicrun.Reapproval) { a.InstallIndependent = false }, "confirmation"},
		{"wrong CI", func(a *epicrun.Reapproval) { a.CI[0].Conclusion = "failure" }, "CI is not green"},
		{"wrong plan", func(a *epicrun.Reapproval) { a.Plan.Snapshot.Validations[0].Claim = "Other claim" }, "plan differs from the current plan"},
		{"missing confirmations", func(a *epicrun.Reapproval) { a.Confirmations = nil }, "confirmation for every"},
		{"extra confirmation", func(a *epicrun.Reapproval) {
			a.Confirmations = []epicrun.TaskConfirmation{{TaskID: "FID-other", Counts: true, BriefVersion: "current"}}
		}, "confirmation for every"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prefix, a := reapprovalAdmissionFixture(t)
			tc.mutate(&a)
			event := reapprovalEvent(a)
			for _, mode := range []string{"commit", "replay", "catch-up"} {
				t.Run(mode, func(t *testing.T) {
					t.Parallel()
					w := newAdmissionWorkspace(t, prefix, mode)
					err := w.admit(t, mode, event)
					if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
						t.Fatalf("admission = %v; want %q", err, tc.want)
					}
				})
			}
		})
	}
}

func TestEpicRunReapprovalAfterWithdrawalRefused(t *testing.T) {
	t.Parallel()
	prefix, a := reapprovalAdmissionFixture(t)
	w := epicrun.Withdrawal{RunID: a.RunID, EpicID: a.EpicID, Actor: a.Actor, Reason: "Withdraw", At: a.At}
	event := admissionEvent("EVT-20261110-000009", "epic.withdraw", "epic", a.EpicID, 4, Effect{
		Op: "insert", Table: "epic_run_withdrawals", PK: map[string]any{"epic_run_id": a.RunID}, Values: map[string]any{"record_json": epicChangeJSON(w)}})
	event.CommandName = event.EventType
	prefix = append(prefix, event)
	reapprove := reapprovalEvent(a)
	reapprove.EventID = "EVT-20261110-000010"
	reapprove.Aggregate.Sequence = 5
	for _, mode := range []string{"commit", "replay", "catch-up"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, prefix, mode)
			if err := w.admit(t, mode, reapprove); err == nil || !strings.Contains(err.Error(), "open epic run") {
				t.Fatalf("re-approval after withdrawal: %v", err)
			}
		})
	}
}

func TestEpicRunReapprovalUnchangedPlanRefused(t *testing.T) {
	t.Parallel()
	prefix, run := preApprovalAdmissionFixture(t)
	prefix = append(prefix, preApprovalEvent(run))
	a := epicrun.Reapproval{ID: "ERA-123", RunID: run.ID, EpicID: run.EpicID, PreviousApprovalID: run.ID, Source: run.Base,
		Plan: run.Plan, Cancelled: run.Cancelled, ProtectedPaths: run.ProtectedPaths, CI: run.CI, InstallIndependent: true,
		Confirmations: []epicrun.TaskConfirmation{}, Actor: run.Actor, Reason: "Try again", At: run.At}
	e := reapprovalEvent(a)
	e.EventID, e.Aggregate.Sequence = "EVT-20261110-000008", 3
	for _, mode := range []string{"commit", "replay", "catch-up"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, prefix, mode)
			if err := w.admit(t, mode, e); err == nil || !strings.Contains(err.Error(), "requires a changed plan") {
				t.Fatalf("unchanged re-approval: %v", err)
			}
		})
	}
}
