package export

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/policy"
)

func TestArchiveDelegatedAnswerRequiresRecordedAuthority(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, reason string
		snapshotMode string
		prepare      func(*policy.Effective, *journal.Event)
	}{
		{name: "authorized"},
		{name: "no snapshot", snapshotMode: "missing", reason: "read delegated answer policy snapshot"},
		{name: "revoked in latest snapshot", snapshotMode: "revoked", reason: "latest default-branch policy"},
		{name: "built-in defaults", snapshotMode: "defaults", reason: "latest default-branch policy"},
		{name: "unlisted actor", reason: "not authorized", prepare: func(p *policy.Effective, _ *journal.Event) {
			p.Orchestrators = []string{"agent:other"}
		}},
		{name: "old policy rules", reason: "not authorized", prepare: func(p *policy.Effective, _ *journal.Event) {
			p.RulesVersion = 4
		}},
		{name: "wrong policy snapshot", reason: "latest default-branch policy", prepare: func(_ *policy.Effective, e *journal.Event) {
			e.Effects[0].Values["binding_json"] = `{"policy_snapshot":2}`
		}},
		{name: "missing binding", reason: "complete immutable record", prepare: func(_ *policy.Effective, e *journal.Event) {
			delete(e.Effects[0].Values, "binding_json")
		}},
		{name: "extra binding field", reason: "canonical policy binding", prepare: func(_ *policy.Effective, e *journal.Event) {
			e.Effects[0].Values["binding_json"] = `{"policy_snapshot":1,"extra":true}`
		}},
		{name: "different attribution", reason: "actor, subject or time differs", prepare: func(_ *policy.Effective, e *journal.Event) {
			e.Effects[0].Values["actor"] = "human:mark"
		}},
		{name: "wrong question", reason: "binds another question", prepare: func(_ *policy.Effective, e *journal.Event) {
			e.Effects[0].Values["binding_id"] = "QST-other"
		}},
		{name: "person with delegated binding", reason: "complete immutable record", prepare: func(_ *policy.Effective, e *journal.Event) {
			e.ActorV2.ActorType, e.ActorV2.ActorID = "human", "mark"
			e.Effects[0].Values["actor"] = "human:mark"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			v, err := newSemanticValidator(testMigrationsFS(t), fiddb.ActiveMigrationVersion)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = v.close() }()
			if _, err := v.conn.Exec(`INSERT INTO issues (id,kind,title,workflow_id,status,created_at,updated_at) VALUES ('FID-a','task','Work','task-default','todo','2026-11-10T00:00:00Z','2026-11-10T00:00:00Z')`); err != nil {
				t.Fatal(err)
			}
			accept := func(e journal.Event) error {
				raw, err := journal.MarshalCanonicalJSON(e)
				if err != nil {
					t.Fatal(err)
				}
				return v.accept(raw)
			}
			for _, e := range []journal.Event{archiveHoldEvent(func(*journal.Event) {}), waitingArchiveEvent()} {
				if err := accept(e); err != nil {
					t.Fatal(err)
				}
			}
			answer := answerArchiveEvent()
			answer.ActorV2.ActorType, answer.ActorV2.ActorID = "agent", "orchestrator"
			answer.Effects[0].Values["actor"] = "agent:orchestrator"
			answer.Effects[0].Values["binding_json"] = `{"policy_snapshot":1}`
			file, err := config.DecodeProject([]byte("[actors]\norchestrators=['agent:orchestrator']"))
			if err != nil {
				t.Fatal(err)
			}
			effective := policy.Resolve(file)
			if test.prepare != nil {
				test.prepare(&effective, &answer)
			}
			sequence := 0
			if test.snapshotMode != "missing" {
				sequence++
				snapshot := delegatedAnswerSnapshot(t, effective, sequence, answer.OccurredAt)
				if test.snapshotMode == "defaults" {
					snapshot.Effects[0].Values["source_ref"] = "built-in defaults"
					snapshot.Effects[0].Values["source_commit"] = nil
				}
				if err := accept(snapshot); err != nil {
					t.Fatal(err)
				}
			}
			if test.snapshotMode == "revoked" {
				sequence++
				effective.Orchestrators = nil
				if err := accept(delegatedAnswerSnapshot(t, effective, sequence, answer.OccurredAt)); err != nil {
					t.Fatal(err)
				}
			}
			answer.EventID = fmt.Sprintf("EVT-20261110-%06d", 4+sequence)
			err = accept(answer)
			if test.reason == "" {
				if err != nil {
					t.Fatal(err)
				}
				var actor string
				if err := v.conn.QueryRow(`SELECT actor FROM person_decisions JOIN questions ON decision_id=person_decisions.id WHERE questions.id='QST-1'`).Scan(&actor); err != nil || actor != "agent:orchestrator" {
					t.Fatalf("delegated decision = %s/%v", actor, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.reason) {
				t.Fatalf("wanted refusal containing %q, got %v", test.reason, err)
			}
			var decisions, open int
			for query, dest := range map[string]*int{
				"SELECT count(*) FROM person_decisions":                    &decisions,
				"SELECT count(*) FROM questions WHERE resolved_at IS NULL": &open,
			} {
				if err := v.conn.QueryRow(query).Scan(dest); err != nil {
					t.Fatal(err)
				}
			}
			if decisions != 0 || open != 1 {
				t.Fatalf("refusal changed decision history or resolved question: %d/%d", decisions, open)
			}
		})
	}
}

// Use canonical snapshots, with the same Event grammar as the writer.
func delegatedAnswerSnapshot(t *testing.T, effective policy.Effective, sequence int, at time.Time) journal.Event {
	t.Helper()
	raw, err := effective.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return journal.Event{
		EventSchema: journal.EventSchemaV2, EventID: fmt.Sprintf("EVT-20261110-%06d", 3+sequence),
		EventType: "policy.snapshotted", CommandName: "policy.snapshot", OccurredAt: at,
		ActorV2:   journal.EventActor{ActorID: "fid", ActorType: "service", Producer: "fid-standalone", ProvenanceRef: "built-in-policy"},
		Aggregate: journal.Aggregate{ID: "policy", Type: "policy", Sequence: sequence},
		Effects: []journal.Effect{{Op: "insert", Table: "policy_snapshots", PK: map[string]any{"sequence": sequence},
			Values: map[string]any{"source_ref": "origin/main", "source_commit": strings.Repeat("a", 40), "digest": effective.Digest(), "effective_json": string(raw)}}},
	}
}
