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

func TestEpicValidationTimingRevisionAdmission(t *testing.T) {
	t.Parallel()
	const why = "Needs the installed build"
	for _, probe := range []struct{ name, action, reason, refusal string }{
		{"valid add", "add", why, ""},
		{"unnormalized add", "add", " " + why, "normalized"},
		{"valid removal", "remove", why, ""},
		{"removal drops reason", "remove", "", "retain validation identity"},
		{"removal changes reason", "remove", "Other reason", "retain validation identity"},
	} {
		t.Run(probe.name, func(t *testing.T) {
			t.Parallel()
			prefix := stateMovePrefix()
			if probe.action == "remove" {
				add := epicValidationEvent("add")
				add.Effects[0].Values["after_landing"] = why
				prefix = append(prefix, add)
			}
			e := epicValidationEvent(probe.action)
			if probe.reason != "" {
				e.Effects[0].Values["after_landing"] = probe.reason
			}
			for _, mode := range []string{"commit", "replay"} {
				t.Run(mode, func(t *testing.T) {
					t.Parallel()
					w := newAdmissionWorkspace(t, prefix, mode)
					err := w.admit(t, mode, e)
					if probe.refusal == "" {
						if err != nil {
							t.Fatal(err)
						}
						conn := openReplayDB(t, filepath.Join(config.LedgerDir(w.root), config.DatabaseFileName))
						defer closeProjectDB(t, conn)
						var got string
						if err := conn.QueryRow(`SELECT after_landing FROM epic_validation_changes WHERE epic_id='FID-e' ORDER BY generation DESC LIMIT 1`).Scan(&got); err != nil || got != why {
							t.Fatalf("revision reason = %q, %v", got, err)
						}
					} else if err == nil || !strings.Contains(err.Error(), probe.refusal) {
						t.Fatalf("admission = %v, want %q", err, probe.refusal)
					}
				})
			}
		})
	}
}

func TestEpicValidationTimingRetryMustMatchRevision(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"Needs the installed build", "Other reason", ""} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			e := epicValidationEvent("add")
			e.Effects[0].Values["after_landing"] = "Needs the installed build"
			req := IdempotencyRequest{OperationScope: e.EventType + ":project-1", IdempotencyKey: "add", RequestDigest: "sha256:" + strings.Repeat("d", 64)}
			e.Idempotency = &EventIdempotency{Key: req.IdempotencyKey, Scope: req.OperationScope, RequestDigest: req.RequestDigest}
			v := epicplan.Validation{ID: "V1", Ordinal: 1, Generation: 1, Claim: "Inspect fixture", Verifier: "human", Recipe: "docs/fixture.md", AfterLanding: reason}
			r := epicplan.Result{EpicID: "FID-e", At: admissionStamp(60), Validation: &v}
			e.Effects = append(e.Effects, idempotencyResultEffect(req, e, "FID-e", epicChangeJSON(r)))
			for _, mode := range []string{"commit", "replay"} {
				t.Run(mode, func(t *testing.T) {
					t.Parallel()
					w := newAdmissionWorkspace(t, stateMovePrefix(), mode)
					err := w.admit(t, mode, e)
					if reason == "Needs the installed build" {
						if err != nil {
							t.Fatal(err)
						}
					} else if err == nil || !strings.Contains(err.Error(), "validation retry differs from revision") {
						t.Fatalf("admission = %v", err)
					}
				})
			}
		})
	}
}

func TestEpicValidationApprovalMustBindTimingReason(t *testing.T) {
	t.Parallel()
	change := epicValidationEvent("add")
	change.Effects[0].Values["after_landing"] = "Needs the installed build"
	prefix := append(stateMovePrefix(), change)
	source := newAdmissionWorkspace(t, prefix, "commit")
	conn := openReplayDB(t, filepath.Join(config.LedgerDir(source.root), config.DatabaseFileName))
	binding, err := epicplan.FullBinding(conn, "FID-e")
	closeProjectDB(t, conn)
	if err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"Needs the installed build", "Other reason", ""} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			snapshot := *binding.Snapshot
			snapshot.Validations = append([]epicplan.Validation(nil), snapshot.Validations...)
			snapshot.Validations[0].AfterLanding = reason
			b := epicplan.Binding{Snapshot: &snapshot, Generation: binding.Generation, Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(epicChangeJSON(snapshot))))}
			e := epicApprovalEvent()
			e.EventID = "EVT-20261110-000007"
			e.Aggregate.Sequence = 2
			e.Effects[0].Values["binding_id"] = b.Digest
			e.Effects[0].Values["binding_json"] = epicChangeJSON(b)
			for _, mode := range []string{"commit", "replay"} {
				t.Run(mode, func(t *testing.T) {
					t.Parallel()
					w := newAdmissionWorkspace(t, prefix, mode)
					err := w.admit(t, mode, e)
					if reason == "Needs the installed build" {
						if err != nil {
							t.Fatal(err)
						}
					} else if err == nil || !strings.Contains(err.Error(), "sign the current plan") {
						t.Fatalf("admission = %v", err)
					}
				})
			}
		})
	}
}
