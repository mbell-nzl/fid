package journal

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicplan"
)

const approvedRecipeDigest = "sha256:da6ebb36f271a5d57272dad287c24be912cfb710da4f20543ec4701583328bf0"

func documentApprovalEvent(t *testing.T, prefix []Event, docs *epicplan.Documents) Event {
	t.Helper()
	source := newAdmissionWorkspace(t, prefix, "commit")
	conn := openReplayDB(t, filepath.Join(config.LedgerDir(source.root), config.DatabaseFileName))
	b, err := epicplan.FullBinding(conn, "FID-e")
	closeProjectDB(t, conn)
	if err != nil {
		t.Fatal(err)
	}
	b.Snapshot.Documents = docs
	b.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(epicChangeJSON(b.Snapshot))))
	e := epicApprovalEvent()
	e.EventID, e.Aggregate.Sequence = "EVT-20261110-000007", 2
	e.Effects[0].Values["binding_id"] = b.Digest
	e.Effects[0].Values["binding_json"] = epicChangeJSON(b)
	return e
}

func recipeDocumentAttestation() *epicplan.Documents {
	return &epicplan.Documents{Commit: strings.Repeat("a", 40), Files: []epicplan.Document{
		{Subject: "V1", Path: "docs/fixture.md", Digest: approvedRecipeDigest},
	}}
}

func TestEpicDocumentApprovalAdmission(t *testing.T) {
	t.Parallel()
	for _, probe := range []string{"valid", "missing", "unlisted", "wrong path", "invalid digest", "invalid commit", "downgrade"} {
		t.Run(probe, func(t *testing.T) {
			t.Parallel()
			prefix := append(stateMovePrefix(), epicValidationEvent("add"))
			docs := recipeDocumentAttestation()
			switch probe {
			case "missing":
				docs.Files[0].Missing, docs.Files[0].Digest = true, ""
			case "unlisted":
				docs.Files = []epicplan.Document{}
			case "wrong path":
				docs.Files[0].Path = "docs/other.md"
			case "invalid digest":
				docs.Files[0].Digest = "sha256:invalid"
			case "invalid commit":
				docs.Commit = "main"
			}
			event := documentApprovalEvent(t, prefix, docs)
			if probe == "downgrade" {
				prefix = append(prefix, event)
				event = documentApprovalEvent(t, prefix, nil)
				event.EventID, event.Aggregate.Sequence = "EVT-20261110-000008", 3
				event.Effects[0].PK["id"] = "PDN-downgrade"
			}
			for _, mode := range []string{"commit", "replay"} {
				t.Run(mode, func(t *testing.T) {
					t.Parallel()
					w := newAdmissionWorkspace(t, prefix, mode)
					err := w.admit(t, mode, event)
					want := probe == "valid" || probe == "missing"
					if (err == nil) != want {
						t.Fatalf("document approval admission = %v, want accepted=%v", err, want)
					}
				})
			}
		})
	}
}

func TestEpicRecipePassAndCloseDocumentEvidence(t *testing.T) {
	t.Parallel()
	for _, probe := range []string{"matching", "changed", "unrecorded", "invalid"} {
		t.Run(probe, func(t *testing.T) {
			t.Parallel()
			prefix := append(stateMovePrefix(), epicValidationEvent("add"))
			prefix = append(prefix, documentApprovalEvent(t, prefix, recipeDocumentAttestation()))
			p := epicplan.Pass{ID: "EVR-pass", EpicID: "FID-e", ValidationID: "V1", Generation: 1, Commit: strings.Repeat("a", 40), Merges: []string{}, Actor: "human:mark", At: admissionStamp(60), Outcome: "passed", DecisionID: "PDN-pass", RecipeDigest: approvedRecipeDigest}
			switch probe {
			case "changed":
				p.RecipeDigest = "sha256:" + strings.Repeat("b", 64)
			case "unrecorded":
				p.RecipeDigest = ""
			case "invalid":
				p.RecipeDigest = "sha256:invalid"
			}
			binding := p
			binding.ID = ""
			pass := admissionEvent("EVT-20261110-000008", "epic.validation.pass", "epic", p.EpicID, 3,
				Effect{Op: "insert", Table: "person_decisions", PK: map[string]any{"id": p.DecisionID}, Values: map[string]any{"kind": "pass-validation", "actor": p.Actor, "subject_type": "epic", "subject_id": p.EpicID, "reason": "Inspected", "binding_id": p.ValidationID, "binding_json": epicChangeJSON(binding), "decided_at": p.At}},
				Effect{Op: "insert", Table: "epic_validation_results", PK: map[string]any{"id": p.ID}, Values: map[string]any{"epic_id": p.EpicID, "ordinal": 1, "generation": 1, "record_json": epicChangeJSON(p)}})
			pass.CommandName = pass.EventType
			if probe == "invalid" || probe == "unrecorded" {
				w := newAdmissionWorkspace(t, prefix, "replay")
				if err := w.admit(t, "replay", pass); err == nil {
					t.Fatal("pass accepted without a valid recipe digest")
				}
				return
			}
			prefix = append(prefix, pass)
			b := epicplan.CloseBinding{ApprovalID: "PDN-epic", Results: []string{p.ID}, Merges: []string{}}
			decision := Effect{Op: "insert", Table: "person_decisions", PK: map[string]any{"id": "PDN-close"}, Values: map[string]any{"kind": "close-epic", "actor": "human:mark", "subject_type": "epic", "subject_id": "FID-e", "reason": "All evidence current", "binding_id": "FID-e", "binding_json": epicChangeJSON(b), "decided_at": admissionStamp(60)}}
			move := Effect{Op: "update", Table: "issues", PK: map[string]any{"id": "FID-e"}, Values: map[string]any{"status": "done", "revision": 2, "updated_at": admissionStamp(60)}, Preconditions: map[string]any{"status": "todo", "revision": 1}}
			closeEvent := admissionEvent("EVT-20261110-000009", "epic.validated-close", "epic", "FID-e", 4, decision, move)
			closeEvent.CommandName = "task.done"
			w := newAdmissionWorkspace(t, prefix, "replay")
			if err := w.admit(t, "replay", closeEvent); (err == nil) != (probe == "matching") {
				t.Fatalf("close with %s recipe digest = %v", probe, err)
			}
		})
	}
}
