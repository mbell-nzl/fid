//go:build fid_epic_rehearsal

package main

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/journal"
)

func dryRunReapproval(t *testing.T, q *sql.DB, f *statusFixture, record epicrun.Reapproval) error {
	t.Helper()
	at, err := time.Parse(time.RFC3339, record.At)
	if err != nil {
		t.Fatal(err)
	}
	aggregate := journal.Aggregate{Type: "epic", ID: record.EpicID}
	aggregate.Sequence, err = journal.NextAggregateSequence(filepath.Join(config.LedgerDir(f.workspace), config.JournalDirName), aggregate)
	if err != nil {
		t.Fatal(err)
	}
	event := journal.Event{EventSchema: 2, EventType: "epic.reapprove", CommandName: "epic.pre-approve", Aggregate: aggregate, OccurredAt: at,
		ActorV2: journal.EventActor{ActorType: "human", ActorID: "mark", Producer: "fid-standalone", ProvenanceRef: "project-local-attribution"},
		Effects: []journal.Effect{{Op: "insert", Table: "epic_run_reapprovals", PK: map[string]any{"id": record.ID}, Values: map[string]any{"epic_run_id": record.RunID, "record_json": encodeTestJSON(t, record)}}}}
	return journal.DryRunProjectEvent(q, event)
}
