//go:build fid_epic_rehearsal

package main

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalLandingReviewJournal(t *testing.T) {
	t.Parallel()
	f, epic, _ := preApprovalFixture(t, "sequential", `[".fid.toml"]`, "")
	approved := runPreApproval(f, preApprovalRunner(t, f, "success"), "human:mark", epic, epic+"\n", true, true)
	if approved.err != nil {
		t.Fatalf("pre-approval: %#v", approved)
	}
	run := decodeCanonicalResult(t, approved.stdout)["run"].(map[string]any)
	runID := run["id"].(string)
	head := run["base"].(map[string]any)["commit"].(string)
	const id = "ELR-rollback"
	const family = "epic.landing-review-recorded"
	writeHistoricalBlockerEvent(t, f, family, family, "epic-landing-review", id, func(q *sql.DB, lock *journal.WriteLock, e journal.Event) error {
		record := map[string]any{
			"id": id, "kind": "rollback", "binding": map[string]any{"epic_id": epic, "run_id": runID, "approval_id": runID, "head": head},
			"rollback": "Revert the epic merge commit.", "recorded_by": "human:mark", "at": e.OccurredAt.Format(time.RFC3339),
		}
		e.Effects = []journal.Effect{{Op: "insert", Table: "epic_landing_reviews", PK: map[string]any{"id": id},
			Values: map[string]any{"epic_run_id": runID, "approval_id": runID, "head": head, "kind": "rollback", "record_json": encodeTestJSON(t, record)}}}
		_, err := journal.CommitEvent(lock, q, e)
		return err
	})
	if rebuilt := f.run("rebuild"); rebuilt.err != nil {
		t.Fatalf("rebuild: %#v", rebuilt)
	}
	evidence := readLandingEvidence(t, reviewRunOptions(f, epic))
	if len(evidence.Records) != 1 || evidence.Records[0].ID != id || evidence.Records[0].Rollback != "Revert the epic merge commit." || !evidence.Records[0].Current {
		t.Fatalf("journal receipt lost after rebuild: %+v", evidence)
	}
	assertLandingReviewAdmission(t, f, *evidence.Binding)
}

func assertLandingReviewAdmission(t *testing.T, f *statusFixture, binding epicreview.Binding) {
	t.Helper()
	q, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = q.Close() }()
	at := f.clock().UTC().Truncate(time.Second)
	makeEvent := func(record epicreview.Record) journal.Event {
		t.Helper()
		effect, err := journal.EpicLandingReviewEffect(record)
		if err != nil {
			t.Fatal(err)
		}
		return journal.Event{EventSchema: journal.EventSchemaV2, EventType: journal.EpicLandingReviewFamily, CommandName: journal.EpicLandingReviewFamily,
			Aggregate: journal.Aggregate{Type: "epic-landing-review", ID: record.ID, Sequence: 1}, OccurredAt: at,
			ActorV2: journal.EventActor{ActorType: "agent", ActorID: "loop", Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"},
			Effects: []journal.Effect{effect}}
	}
	in := landingReviewInput(epicreview.Primary, "agent:reviewer", "review-session")
	record := epicreview.Record{ID: "ELR-primary", Kind: epicreview.Primary, Binding: binding,
		Review: &in, RecordedBy: "agent:loop", At: at.Format(time.RFC3339)}
	if err := journal.DryRunProjectEvent(q, makeEvent(record)); err != nil {
		t.Fatalf("valid review event refused: %v", err)
	}
	for _, tc := range []struct {
		name   string
		change func(*journal.Event)
	}{
		{"head column", func(e *journal.Event) { e.Effects[0].Values["head"] = strings.Repeat("a", 40) }},
		{"kind column", func(e *journal.Event) { e.Effects[0].Values["kind"] = "rollback" }},
		{"actor", func(e *journal.Event) { e.ActorV2.ActorID = "other" }},
		{"aggregate", func(e *journal.Event) { e.Aggregate.ID = "ELR-other" }},
		{"extra effect", func(e *journal.Event) { e.Effects = append(e.Effects, e.Effects[0]) }},
		{"approval", func(e *journal.Event) {
			changed := record
			changed.Binding.ApprovalID = "EPR-other"
			*e = makeEvent(changed)
		}},
		{"epic", func(e *journal.Event) {
			changed := record
			changed.Binding.EpicID = "FID-other"
			*e = makeEvent(changed)
		}},
	} {
		event := makeEvent(record)
		tc.change(&event)
		if err := journal.DryRunProjectEvent(q, event); err == nil {
			t.Errorf("journal admitted mismatching landing review %s", tc.name)
		}
	}
}
