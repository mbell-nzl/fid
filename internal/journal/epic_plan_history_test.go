package journal

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicplan"
)

func fullEpicApprovalPrefix(t *testing.T) []Event {
	t.Helper()
	prefix := stateMovePrefix()
	source := newAdmissionWorkspace(t, prefix, "commit")
	conn := openReplayDB(t, filepath.Join(config.LedgerDir(source.root), config.DatabaseFileName))
	binding, err := epicplan.FullBinding(conn, "FID-e")
	closeProjectDB(t, conn)
	if err != nil {
		t.Fatal(err)
	}
	approval := epicApprovalEvent()
	approval.Effects[0].Values["binding_id"] = binding.Digest
	approval.Effects[0].Values["binding_json"] = epicChangeJSON(binding)
	return append(prefix, approval)
}

func addValidationAfterFullApproval(prefix []Event) []Event {
	change := epicValidationEvent("add")
	change.EventID = "EVT-20261110-000007"
	change.Aggregate.Sequence = 2
	return append(prefix, change)
}

func assertEpicHistoryRefused(t *testing.T, prefix []Event, event Event, reason string) {
	t.Helper()
	for _, mode := range []string{"commit", "replay"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			w := newAdmissionWorkspace(t, prefix, mode)
			if err := w.admit(t, mode, event); err == nil || !strings.Contains(err.Error(), reason) {
				t.Fatalf("admission = %v, want refusal naming %q", err, reason)
			}
			conn := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), config.DatabaseFileName))
			defer closeProjectDB(t, conn)
			// A full replay projects the valid prefix before refusing the final Event.
			var state string
			var revision, decisions int
			if err := conn.QueryRow(`SELECT status,revision FROM issues WHERE id='FID-e'`).Scan(&state, &revision); err != nil {
				t.Fatal(err)
			}
			if err := conn.QueryRow(`SELECT count(*) FROM person_decisions WHERE subject_id='FID-e'`).Scan(&decisions); err != nil {
				t.Fatal(err)
			}
			if state != "todo" || revision != 1 || decisions != 1 {
				t.Fatalf("refused Event changed epic state: %s/%d with %d decisions", state, revision, decisions)
			}
		})
	}
}

func TestEpicPlanRejectsLegacyApprovalAfterFullPlan(t *testing.T) {
	t.Parallel()
	prefix := addValidationAfterFullApproval(fullEpicApprovalPrefix(t))
	binding := epicplan.ListBinding([]epicplan.Validation{{ID: "V1", Ordinal: 1, Generation: 1, Claim: "Inspect fixture", Verifier: "human", Recipe: "docs/fixture.md"}}, 1)
	legacy := epicApprovalEvent()
	legacy.EventID = "EVT-20261110-000008"
	legacy.Aggregate.Sequence = 3
	legacy.Effects[0].PK["id"] = "PDN-legacy"
	legacy.Effects[0].Values["binding_id"] = binding.Digest
	legacy.Effects[0].Values["binding_json"] = epicChangeJSON(binding)
	assertEpicHistoryRefused(t, prefix, legacy, "epic approval requires a full plan")
}

func TestEpicPlanRejectsLegacyCloseAfterFullPlan(t *testing.T) {
	t.Parallel()
	for _, stale := range []bool{false, true} {
		name := "current"
		if stale {
			name = "stale"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			prefix := fullEpicApprovalPrefix(t)
			id, seq := "EVT-20261110-000007", 2
			if stale {
				prefix = addValidationAfterFullApproval(prefix)
				id, seq = "EVT-20261110-000008", 3
			}
			decision := Effect{Op: "insert", Table: "person_decisions", PK: map[string]any{"id": "PDN-close"}, Values: map[string]any{"kind": "close-epic", "actor": "human:mark", "subject_type": "epic", "subject_id": "FID-e", "reason": "Finished", "binding_id": "FID-e", "decided_at": admissionStamp(60)}}
			move := Effect{Op: "update", Table: "issues", PK: map[string]any{"id": "FID-e"}, Values: map[string]any{"status": "done", "revision": 2, "updated_at": admissionStamp(60)}, Preconditions: map[string]any{"status": "todo", "revision": 1}}
			event := admissionEvent(id, "epic.closed", "epic", "FID-e", seq, decision, move)
			event.CommandName = "task.done"
			assertEpicHistoryRefused(t, prefix, event, "epic close requires plan evidence")
		})
	}
}

func TestEpicPlanValidatedCloseRequiresCurrentFullPlan(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"commit", "replay"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			for _, stale := range []bool{false, true} {
				name := "current"
				if stale {
					name = "stale"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					prefix := fullEpicApprovalPrefix(t)
					id, seq := "EVT-20261110-000007", 2
					if stale {
						// Change the validation generation without leaving any
						// missing results or changing the close binding itself.
						remove := epicValidationEvent("remove")
						remove.EventID, remove.Aggregate.Sequence = "EVT-20261110-000008", 3
						prefix = append(addValidationAfterFullApproval(prefix), remove)
						id, seq = "EVT-20261110-000009", 4
					}
					b := epicplan.CloseBinding{ApprovalID: "PDN-epic", Results: []string{}, Merges: []string{}}
					decision := Effect{Op: "insert", Table: "person_decisions", PK: map[string]any{"id": "PDN-close"}, Values: map[string]any{"kind": "close-epic", "actor": "human:mark", "subject_type": "epic", "subject_id": "FID-e", "reason": "All evidence current", "binding_id": "FID-e", "binding_json": epicChangeJSON(b), "decided_at": admissionStamp(60)}}
					move := Effect{Op: "update", Table: "issues", PK: map[string]any{"id": "FID-e"}, Values: map[string]any{"status": "done", "revision": 2, "updated_at": admissionStamp(60)}, Preconditions: map[string]any{"status": "todo", "revision": 1}}
					event := admissionEvent(id, "epic.validated-close", "epic", "FID-e", seq, decision, move)
					event.CommandName, event.ActorV2 = "task.done", statePerson
					w := newAdmissionWorkspace(t, prefix, mode)
					err := w.admit(t, mode, event)
					wantState, wantRevision, wantDecisions := "done", 2, 1
					if stale {
						if err == nil || !strings.Contains(err.Error(), "epic close binding differs from current plan") {
							t.Fatalf("stale close admission = %v, want plan mismatch", err)
						}
						wantState, wantRevision, wantDecisions = "todo", 1, 0
					} else if err != nil {
						t.Fatalf("current close admission = %v", err)
					}
					conn := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), config.DatabaseFileName))
					defer closeProjectDB(t, conn)
					var state string
					var revision, decisions int
					if err := conn.QueryRow(`SELECT status,revision FROM issues WHERE id='FID-e'`).Scan(&state, &revision); err != nil {
						t.Fatal(err)
					}
					if err := conn.QueryRow(`SELECT count(*) FROM person_decisions WHERE subject_id='FID-e' AND kind='close-epic'`).Scan(&decisions); err != nil {
						t.Fatal(err)
					}
					if state != wantState || revision != wantRevision || decisions != wantDecisions {
						t.Fatalf("epic after close admission: %s/%d with %d close decisions, want %s/%d with %d", state, revision, decisions, wantState, wantRevision, wantDecisions)
					}
				})
			}
		})
	}
}
