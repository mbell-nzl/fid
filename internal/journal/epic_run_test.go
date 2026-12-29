package journal

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/policy"
)

func preApprovalAdmissionFixture(t *testing.T, recipe ...string) ([]Event, epicrun.Record) {
	t.Helper()
	prefix := stateMovePrefix()
	epic := &prefix[3]
	epic.Effects = append(epic.Effects[:1], Effect{Op: "insert", Table: "epic_metadata", PK: map[string]any{"issue_id": "FID-e"}, Values: map[string]any{"scheduling": "sequential"}}, epic.Effects[1])
	validation := epicValidationEvent("add")
	validation.Effects[0].Values["verifier"] = "review:code"
	validation.Effects[0].Values["recipe"] = ""
	if len(recipe) != 0 {
		validation.Effects[0].Values["recipe"] = recipe[0]
	}
	prefix = append(prefix, validation)
	w := newAdmissionWorkspace(t, prefix, "commit")
	q := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), "fid.sqlite"))
	defer closeProjectDB(t, q)
	binding, err := epicplan.FullBinding(q, "FID-e")
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("a", 40)
	docs := &epicplan.Documents{Files: []epicplan.Document{}}
	if len(recipe) != 0 {
		docs.Commit = sha
		docs.Files = append(docs.Files, epicplan.Document{Subject: "V1", Path: recipe[0], Digest: "sha256:" + strings.Repeat("a", 64)})
	}
	binding, err = epicplan.BoundRunDocuments(q, "FID-e", binding, docs)
	if err != nil {
		t.Fatal(err)
	}
	r := epicrun.Record{Version: epicrun.RecordVersion, ID: "EPR-123", EpicID: "FID-e", Branch: "epic/FID-e", Base: policy.Source{Ref: "origin/main", Commit: sha}, Repository: "owner/practice", Plan: binding, Cancelled: []string{}, ProtectedPaths: []string{".fid.toml"}, CI: []github.WorkflowRun{{ID: 1, Attempt: 1, WorkflowID: 1, Name: "CI", Path: ".github/workflows/ci.yml", Event: "push", HeadSHA: sha, HeadBranch: "main", Status: "completed", Conclusion: "success", URL: "https://github.com/owner/practice/actions/runs/1"}}, InstallIndependent: true, Actor: "human:mark", Reason: "Reviewed the plan", At: admissionStamp(60)}
	return prefix, r
}

func preApprovalEvent(r epicrun.Record) Event {
	e := admissionEvent("EVT-20261110-000007", "epic.pre-approve", "epic", r.EpicID, 2, Effect{Op: "insert", Table: "epic_runs", PK: map[string]any{"id": r.ID}, Values: map[string]any{"epic_id": r.EpicID, "record_json": epicChangeJSON(r)}})
	e.CommandName = e.EventType
	return e
}

func TestEpicRunPreApprovalAdmission(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		mutate func(*epicrun.Record)
		want   string
	}{
		{"valid", func(*epicrun.Record) {}, ""},
		{"unknown record version", func(r *epicrun.Record) { r.Version = epicrun.RecordVersion + 1 }, "unsupported pre-approval record version"},
		{"wrong branch", func(r *epicrun.Record) { r.Branch = "main" }, "identity"},
		{"default branch collision", func(r *epicrun.Record) {
			r.Base.Ref = "origin/" + r.Branch
			r.CI[0].HeadBranch = r.Branch
		}, "default branch"},
		{"confirmation missing", func(r *epicrun.Record) { r.InstallIndependent = false }, "confirmation"},
		{"self unprotected", func(r *epicrun.Record) { r.ProtectedPaths = []string{"internal/**"} }, ".fid.toml"},
		{"non-green CI", func(r *epicrun.Record) { r.CI[0].Conclusion = "failure" }, "CI is not green"},
		{"wrong CI branch", func(r *epicrun.Record) { r.CI[0].HeadBranch = "other" }, "CI run"},
		{"wrong actor", func(r *epicrun.Record) { r.Actor = "human:other" }, "differs from Event"},
		{"changed plan", func(r *epicrun.Record) { r.Plan.Snapshot.Validations[0].Claim = "Different claim" }, "differs from the current plan"},
		{"unbound plan", func(r *epicrun.Record) { r.Plan.Snapshot.Documents = nil }, "full current plan"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prefix, r := preApprovalAdmissionFixture(t)
			tc.mutate(&r)
			event := preApprovalEvent(r)
			for _, mode := range admissionModes(event) {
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

func TestEpicRunWithdrawalAdmission(t *testing.T) {
	t.Parallel()
	prefix, r := preApprovalAdmissionFixture(t)
	prefix = append(prefix, preApprovalEvent(r))
	validWithdrawal := epicrun.Withdrawal{RunID: r.ID, EpicID: r.EpicID, Actor: "human:mark", Reason: "Stop work", At: admissionStamp(60)}
	for _, tc := range []struct {
		name, want string
		mutate     func(*epicrun.Withdrawal)
	}{
		{"valid", "", func(*epicrun.Withdrawal) {}},
		{"other run", "open epic run", func(w *epicrun.Withdrawal) { w.RunID = "EPR-other" }},
		{"agent", "differs from Event", func(w *epicrun.Withdrawal) { w.Actor = "agent:builder" }},
		{"missing reason", "differs from Event", func(w *epicrun.Withdrawal) { w.Reason = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := validWithdrawal
			tc.mutate(&w)
			event := admissionEvent("EVT-20261110-000008", "epic.withdraw", "epic", r.EpicID, 3, Effect{Op: "insert", Table: "epic_run_withdrawals", PK: map[string]any{"epic_run_id": w.RunID}, Values: map[string]any{"record_json": epicChangeJSON(w)}})
			event.CommandName = event.EventType
			for _, mode := range []string{"commit", "replay", "catch-up"} {
				t.Run(mode, func(t *testing.T) {
					t.Parallel()
					workspace := newAdmissionWorkspace(t, prefix, mode)
					err := workspace.admit(t, mode, event)
					if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
						t.Fatalf("admission = %v; want %q", err, tc.want)
					}
				})
			}
		})
	}
}

func TestEarlierRehearsalPreApprovalRefused(t *testing.T) {
	t.Parallel()
	prefix, run := preApprovalAdmissionFixture(t)
	for _, tc := range []struct {
		name    string
		version any
	}{{"unversioned", nil}, {"default-comparison", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			event := preApprovalEvent(run)
			var raw map[string]any
			if err := json.Unmarshal([]byte(event.Effects[0].Values["record_json"].(string)), &raw); err != nil {
				t.Fatal(err)
			}
			if tc.version == nil {
				delete(raw, "version")
			} else {
				raw["version"] = tc.version
			}
			event.Effects[0].Values["record_json"] = epicChangeJSON(raw)
			for _, mode := range admissionModes(event) {
				t.Run(mode, func(t *testing.T) {
					t.Parallel()
					w := newAdmissionWorkspace(t, prefix, mode)
					if err := w.admit(t, mode, event); err == nil || !strings.Contains(err.Error(), "earlier rehearsal build") {
						t.Fatalf("earlier pre-approval must be refused: %v", err)
					}
				})
			}
		})
	}
}
