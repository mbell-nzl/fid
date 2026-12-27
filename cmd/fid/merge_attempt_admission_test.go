package main

import (
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

// The same journal admission path checks live append, replay and archive
// import. Test the outcome wire shape without the CLI's own checks.
func TestMergeOutcomeJournalAdmission(t *testing.T) {
	t.Parallel()
	f, task, h := automaticFixture(t)
	intent := recordAutomaticIntent(t, f, task, h)
	at := f.clock().UTC().Truncate(time.Second)
	commit := strings.Repeat("b", 40)
	conn, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	for _, name := range []string{"valid", "wrong actor", "actor differs from event", "missing attempt", "missing merge commit", "unknown with commit", "bad outcome", "wrong time", "extra effect"} {
		t.Run(name, func(t *testing.T) {
			values := map[string]any{"intent_id": intent, "actor": "agent:loop", "outcome": "merged", "merge_commit": commit, "at": at.Format(time.RFC3339)}
			event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "merge.automatic-finished", CommandName: "merge.finish", OccurredAt: at,
				ActorV2:   journal.EventActor{ActorType: "agent", ActorID: "loop", Producer: "fid-standalone", ProvenanceRef: "test"},
				Aggregate: journal.Aggregate{Type: "merge-outcome", ID: "AMO-123456", Sequence: 1},
				Effects:   []journal.Effect{{Op: "insert", Table: "automatic_merge_outcomes", PK: map[string]any{"id": "AMO-123456"}, Values: values}}}
			switch name {
			case "wrong actor":
				values["actor"], event.ActorV2.ActorID = "agent:other", "other"
			case "actor differs from event":
				event.ActorV2.ActorID = "other"
			case "missing attempt":
				values["intent_id"] = "AMI-absent"
			case "missing merge commit":
				values["merge_commit"] = ""
			case "unknown with commit":
				values["outcome"] = "unknown"
			case "bad outcome":
				values["outcome"] = "failed"
			case "wrong time":
				values["at"] = at.Add(-time.Hour).Format(time.RFC3339)
			case "extra effect":
				event.Effects = append(event.Effects, event.Effects[0])
			}
			err := journal.DryRunProjectEvent(conn, event)
			if (err == nil) != (name == "valid") {
				t.Fatalf("dry-run %s: %v", name, err)
			}
			var count int
			if err := conn.QueryRow("SELECT count(*) FROM automatic_merge_outcomes").Scan(&count); err != nil || count != 0 {
				t.Fatalf("dry-run changed ledger: %d/%v", count, err)
			}
		})
	}
}

func TestMergeObservationJournalRequiresConfirmedOutcome(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, attributionJSON     string
		attempt, automatic, valid bool
	}{
		{"unresolved attempt", `,"attribution":"unclear"`, true, false, true},
		{"false automatic", `,"attribution":"automatic"`, true, true, false},
		{"false manual", `,"attribution":"manual"`, true, false, false},
		{"missing attribution", "", true, false, false},
		{"manual without attempt", `,"attribution":"manual"`, false, false, true},
		{"historical manual", "", false, false, true},
		{"null attribution", `,"attribution":null`, false, false, false},
		{"empty attribution", `,"attribution":""`, false, false, false},
		{"mis-cased attribution", `,"ATTRIBUTION":"manual"`, false, false, false},
		{"numeric attribution", `,"attribution":123`, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, task, h := automaticFixture(t)
			intent := ""
			if tc.attempt {
				intent = recordAutomaticIntent(t, f, task, h)
			}
			facts := doneFacts(t, f, task)
			at := f.clock().UTC().Truncate(time.Second)
			pr := facts.PR
			record := mergerecord.Merge{ID: "MRG-123456", TaskID: task, HandoffID: h["id"].(string),
				PR: pr.URL, Number: pr.Number, Repository: pr.BaseRepository.String(), BaseBranch: pr.BaseRef,
				MergeCommit: pr.MergeCommit, HeadSHA: pr.HeadSHA, HeadTree: facts.HeadTree, MergedAt: at.Format(time.RFC3339),
				ObservedAt: at.Format(time.RFC3339), Automatic: tc.automatic}
			if tc.automatic {
				record.IntentID = intent
			}
			raw, err := journal.MarshalCanonicalJSON(record)
			if err != nil {
				t.Fatal(err)
			}
			wire := strings.TrimSuffix(string(raw), "}") + tc.attributionJSON + "}"
			event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: "merge.observed", CommandName: "merge.observe", OccurredAt: at,
				ActorV2:   journal.EventActor{ActorType: "agent", ActorID: "observer", Producer: "fid-standalone", ProvenanceRef: "test"},
				Aggregate: journal.Aggregate{Type: "merge", ID: record.ID, Sequence: 1}, Effects: []journal.Effect{{Op: "insert", Table: "merge_observations",
					PK: map[string]any{"id": record.ID}, Values: map[string]any{"task_id": task, "handoff_id": record.HandoffID, "merge_commit": record.MergeCommit, "record_json": wire}}}}
			conn, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			err = journal.DryRunProjectEvent(conn, event)
			if (err == nil) != tc.valid {
				t.Fatalf("admission=%v for %s", err, tc.name)
			}
		})
	}
}
