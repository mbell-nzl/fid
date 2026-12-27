package main

import (
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

// Append the pre-attempt Event-v2 wire shapes with no attempt key or
// attribution field. They must still replay with their original meaning.
func TestLegacyMergeRecordsReplayUnchanged(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"automatic", "manual", "unused legacy intent"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, task, h := automaticFixture(t)
			facts := doneFacts(t, f, task)
			now := f.clock().UTC().Truncate(time.Second)
			at := now.Format(time.RFC3339)
			intentID := "AMI-123456"
			if name != "manual" {
				loaded, err := policy.Load(f.workspace)
				if err != nil {
					t.Fatal(err)
				}
				fp, err := fingerprint.Compute(f.workspace, h["base"].(string), h["head"].(string))
				if err != nil {
					t.Fatal(err)
				}
				intent := mergerecord.Intent{ID: intentID, TaskID: task, HandoffID: h["id"].(string), Head: h["head"].(string), Actor: "agent:loop",
					At: at, Policy: loaded.Effective, SourceRef: loaded.Source.Ref, DefaultCommit: loaded.Source.Commit, Binding: reviewrecord.Bind(fp)}
				appendLegacyMergeEvent(t, f, now, "merge.automatic-recorded", "merge.record", "merge-intent", intentID, "loop", "automatic_merge_intents", intent,
					map[string]any{"task_id": task, "handoff_id": h["id"], "head": h["head"]})
			}
			if name == "unused legacy intent" {
				_, m, _ := observeAutomaticFixture(t, f, task, h, h["head"].(string))
				if m.Automatic || m.Attribution != "unclear" {
					t.Fatalf("unresolved legacy intent credited the loop: %+v", m)
				}
				return
			}

			pr := facts.PR
			m := mergerecord.Merge{ID: "MRG-123456", TaskID: task, HandoffID: h["id"].(string), PR: pr.URL, Number: pr.Number, Repository: pr.BaseRepository.String(),
				BaseBranch: pr.BaseRef, MergeCommit: pr.MergeCommit, HeadSHA: pr.HeadSHA, HeadTree: facts.HeadTree, MergedAt: at, ObservedAt: at}
			if name == "automatic" {
				m.Automatic, m.IntentID = true, intentID
			}
			appendLegacyMergeEvent(t, f, now, "merge.observed", "merge.observe", "merge", m.ID, "observer", "merge_observations", m,
				map[string]any{"task_id": task, "handoff_id": m.HandoffID, "merge_commit": m.MergeCommit})
			options := mergework.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, TaskID: task, Actor: "agent:observer", Clock: f.clock}
			if _, err := mergework.RecordCI(options, m.ID, pr.BaseRepository, completedCI(*pr)); err != nil {
				t.Fatal(err)
			}
			conn, err := reviewwork.OpenProjection(f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			call, err := reviewrecord.FirstCall(conn, m.HandoffID)
			if err != nil || (call == nil) != m.Automatic {
				t.Fatalf("legacy person call=%+v/%v", call, err)
			}
			stop, err := mergerecord.ActiveStop(conn)
			if err != nil || (stop != "") != m.Automatic {
				t.Fatalf("legacy stop=%q/%v", stop, err)
			}
			_ = conn.Close()
			before := automaticState(t, f.workspace)
			runFIDCommand(t, f.workspace, "rebuild")
			if automaticState(t, f.workspace) != before {
				t.Fatal("replay changed historical rows")
			}
			shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
			if shown["merge"].(map[string]any)["attribution"] != name {
				t.Fatalf("legacy attribution changed: %v", shown["merge"])
			}
		})
	}
}

func appendLegacyMergeEvent(t *testing.T, f *statusFixture, at time.Time, family, command, aggregate, id, actor, table string, record any, values map[string]any) {
	t.Helper()
	raw, err := journal.MarshalCanonicalJSON(record)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"attempt_key"`) || strings.Contains(string(raw), `"attribution"`) {
		t.Fatal("legacy wire shape contains a new field")
	}
	values["record_json"] = string(raw)
	event := journal.Event{EventSchema: journal.EventSchemaV2, EventType: family, CommandName: command, OccurredAt: at,
		ActorV2:   journal.EventActor{ActorType: "agent", ActorID: actor, Producer: "fid-standalone", ProvenanceRef: "test"},
		Aggregate: journal.Aggregate{ID: id, Type: aggregate, Sequence: 1}, Effects: []journal.Effect{{Op: "insert", Table: table, PK: map[string]any{"id": id}, Values: values}}}
	err = journal.WithLock(f.workspace, journal.LockOwner{Command: "test historical merge"}, func(lock *journal.WriteLock) error {
		conn, err := reviewwork.OpenProjection(f.workspace)
		if err != nil {
			return err
		}
		defer func() { _ = conn.Close() }()
		_, err = journal.CommitEvent(lock, conn, event)
		return err
	})
	if err != nil {
		t.Fatalf("append legacy %s: %v", family, err)
	}
}
