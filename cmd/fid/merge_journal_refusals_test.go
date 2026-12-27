package main

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

// Exercise journal admission directly, bypassing the CLI's own guards. The
// dry-run transaction uses the same family validators as append and replay.
func TestMergeJournalRefusals(t *testing.T) {
	t.Parallel()
	f, task, h := automaticFixture(t)
	second, other := secondReadyMergeFixture(t, f)
	shown, _ := lifecycleResult(t, second.run("--json", "show", other), "issue.show")
	oh := shown["handoff"].(map[string]any)
	if h["id"] == oh["id"] || h["head"] != oh["head"] {
		t.Fatal("need distinct hand-offs at the same head")
	}
	commit, different := strings.Repeat("b", 40), strings.Repeat("c", 40)
	recordAttempt := func(key, outcome string) string {
		t.Helper()
		r, _ := lifecycleResult(t, f.run("--json", "merge", "record", task, "--handoff", h["id"].(string), "--head", h["head"].(string), "--actor", "agent:loop", "--attempt", key), "merge.record")
		id := r["id"].(string)
		if outcome != "" {
			args := []string{"--json", "merge", "finish", id, "--outcome", outcome, "--actor", "agent:loop"}
			if outcome == mergerecord.Merged {
				args = append(args, "--merge-commit", commit)
			}
			lifecycleResult(t, f.run(args...), "merge.finish")
		}
		return id
	}
	pending := recordAttempt("pending", "")
	merged := recordAttempt("merged", mergerecord.Merged)
	refused := recordAttempt("refused", mergerecord.Refused)
	unknown := recordAttempt("unknown", mergerecord.Unknown)
	conn, err := reviewwork.OpenProjection(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	intent, err := mergerecord.IntentByID(conn, pending)
	if err != nil {
		t.Fatal(err)
	}
	// A fresh key and ID allow another valid attempt against the same hand-off.
	at := f.clock().UTC().Truncate(time.Second)
	intent.ID, intent.AttemptKey, intent.At = "AMI-123456", "fresh", at.Format(time.RFC3339)
	legacyIntent := intent
	legacyIntent.ID, legacyIntent.AttemptKey = "AMI-234567", ""
	appendLegacyMergeEvent(t, f, at, "merge.automatic-recorded", "merge.record", "merge-intent", legacyIntent.ID, "loop", "automatic_merge_intents", legacyIntent,
		map[string]any{"task_id": task, "handoff_id": legacyIntent.HandoffID, "head": legacyIntent.Head})
	record := mergeAdmissionEvent(at, "merge.automatic-recorded", "merge.record", "merge-intent", intent.ID, "automatic_merge_intents",
		map[string]any{"task_id": task, "handoff_id": intent.HandoffID, "head": intent.Head, "record_json": mergeAdmissionJSON(t, intent)})
	extraIntent := intent
	extraIntent.ID, extraIntent.AttemptKey = "AMI-345678", "extra"
	extraRecord := journal.Effect{Op: "insert", Table: "automatic_merge_intents", PK: map[string]any{"id": extraIntent.ID},
		Values: map[string]any{"task_id": task, "handoff_id": extraIntent.HandoffID, "head": extraIntent.Head, "record_json": mergeAdmissionJSON(t, extraIntent)}}
	finish := func(id, outcome, sha string) journal.Event {
		return mergeAdmissionEvent(at, "merge.automatic-finished", "merge.finish", "merge-outcome", "AMO-123456", "automatic_merge_outcomes",
			map[string]any{"intent_id": id, "outcome": outcome, "merge_commit": sha, "actor": "agent:loop", "at": at.Format(time.RFC3339)})
	}
	observation := func(taskID string) mergerecord.Merge {
		t.Helper()
		handoff, err := reviewrecord.LatestHandoff(conn, taskID)
		if err != nil {
			t.Fatal(err)
		}
		pr, err := github.ParsePRURL(handoff.PR)
		if err != nil {
			t.Fatal(err)
		}
		return mergerecord.Merge{ID: "MRG-123456", TaskID: taskID, HandoffID: handoff.ID, PR: handoff.PR, Number: pr.Number,
			Repository: pr.Repository.String(), BaseBranch: "trunk", MergeCommit: commit, HeadSHA: handoff.Head, HeadTree: handoff.Tree,
			MergedAt: at.Format(time.RFC3339), ObservedAt: at.Format(time.RFC3339), Attribution: mergerecord.Automatic, Automatic: true, IntentID: merged}
	}
	observe := func(m mergerecord.Merge) journal.Event {
		return mergeAdmissionEvent(at, "merge.observed", "merge.observe", "merge", m.ID, "merge_observations",
			map[string]any{"task_id": m.TaskID, "handoff_id": m.HandoffID, "merge_commit": m.MergeCommit, "record_json": mergeAdmissionJSON(t, m)})
	}
	confirmed := observe(observation(task))
	wrongHandoff := observation(other)
	wrongHead := observation(task)
	wrongHead.HeadSHA = different
	manualOther, manualHead := wrongHandoff, wrongHead
	manualOther.Attribution, manualOther.Automatic, manualOther.IntentID = mergerecord.Manual, false, ""
	manualHead.Attribution, manualHead.Automatic, manualHead.IntentID = mergerecord.Manual, false, ""
	falseManual := observation(task)
	falseManual.Attribution, falseManual.Automatic, falseManual.IntentID = mergerecord.Manual, false, ""
	falseUnclear := falseManual
	falseUnclear.Attribution = mergerecord.Unclear
	ending := finish(pending, mergerecord.Merged, commit)
	extraEnding := finish(unknown, mergerecord.Refused, "").Effects[0]
	extraEnding.PK["id"] = "AMO-345678"
	manualOther.ID = "MRG-345678"
	extraObservation := observe(manualOther).Effects[0]
	oldTime := at.Add(-time.Hour)
	before := automaticState(t, f.workspace)

	for _, tc := range []struct {
		name  string
		event journal.Event
		field string
		value any
		valid bool
	}{
		{"record valid", record, "", nil, true},
		{"record wrong command", record, "command", "merge.finish", false},
		{"record person actor", record, "actor_type", "human", false},
		{"record wrong actor", record, "actor_id", "other", false},
		{"record wrong time", record, "time", oldTime, false},
		{"record wrong sequence", record, "sequence", 2, false},
		{"record wrong aggregate type", record, "aggregate_type", "merge", false},
		{"record repository capture", record, "repository", nil, false},
		{"record idempotency envelope", record, "idempotency", nil, false},
		{"record extra insert", record, "extra_effect", extraRecord, false},
		{"record wrong aggregate id", record, "aggregate_id", "AMI-654321", false},
		{"record wrong embedded id", record, "json.id", "AMI-654321", false},
		{"record wrong task column", record, "row.task_id", other, false},
		{"record wrong handoff column", record, "row.handoff_id", oh["id"], false},
		{"record wrong head column", record, "row.head", different, false},
		{"record other task", record, "both.task_id", other, false},
		{"record other handoff", record, "both.handoff_id", oh["id"], false},
		{"record other head", record, "both.head", different, false},
		{"record invalid attempt key", record, "json.attempt_key", "bad key", false},
		{"record repeated attempt key", record, "json.attempt_key", "pending", false},
		{"record invalid policy", record, "json.policy.rules_version", 0, false},
		{"record wrong source ref", record, "json.source_ref", "main", false},
		{"record missing source branch", record, "json.source_ref", "origin/", false},
		{"record invalid default commit", record, "json.default_commit", "bad", false},
		{"record wrong default commit", record, "json.default_commit", different, false},
		{"record wrong binding algorithm", record, "json.binding.algorithm", "bad", false},
		{"record invalid fingerprint", record, "json.binding.fingerprint", "bad", false},
		{"record wrong fingerprint", record, "json.binding.fingerprint", strings.Repeat("f", 64), false},
		{"record wrong binding base", record, "json.binding.base", different, false},
		{"record wrong binding head", record, "json.binding.head", different, false},
		{"finish valid", ending, "", nil, true},
		{"finish wrong command", ending, "command", "merge.record", false},
		{"finish person actor", ending, "actor_type", "human", false},
		{"finish wrong event actor", ending, "actor_id", "other", false},
		{"finish wrong actor column", ending, "row.actor", "agent:other", false},
		{"finish different attempt actor", ending, "both_actor", "other", false},
		{"finish wrong time", ending, "time", oldTime, false},
		{"finish wrong time column", ending, "row.at", oldTime.Format(time.RFC3339), false},
		{"finish before attempt", ending, "both_time", oldTime, false},
		{"finish wrong sequence", ending, "sequence", 2, false},
		{"finish wrong aggregate type", ending, "aggregate_type", "merge", false},
		{"finish repository capture", ending, "repository", nil, false},
		{"finish idempotency envelope", ending, "idempotency", nil, false},
		{"finish extra insert", ending, "extra_effect", extraEnding, false},
		{"finish wrong aggregate id", ending, "aggregate_id", "AMO-654321", false},
		{"finish absent attempt", ending, "row.intent_id", "AMI-absent", false},
		{"finish legacy intent", ending, "row.intent_id", legacyIntent.ID, false},
		{"finish unknown outcome", ending, "row.outcome", "failed", false},
		{"finish missing commit", ending, "row.merge_commit", "", false},
		{"finish malformed commit", ending, "row.merge_commit", "bad", false},
		{"finish refused with commit", ending, "row.outcome", mergerecord.Refused, false},
		{"finish unknown with commit", ending, "row.outcome", mergerecord.Unknown, false},
		{"finish duplicate merged", finish(merged, mergerecord.Merged, commit), "", nil, false},
		{"finish conflicting merge commit", finish(merged, mergerecord.Merged, different), "", nil, false},
		{"finish refused after merged", finish(merged, mergerecord.Refused, ""), "", nil, false},
		{"finish unknown after merged", finish(merged, mergerecord.Unknown, ""), "", nil, false},
		{"finish duplicate refused", finish(refused, mergerecord.Refused, ""), "", nil, false},
		{"finish merged after refused", finish(refused, mergerecord.Merged, commit), "", nil, false},
		{"finish unknown after refused", finish(refused, mergerecord.Unknown, ""), "", nil, false},
		{"finish duplicate unknown", finish(unknown, mergerecord.Unknown, ""), "", nil, false},
		{"finish merged after unknown", finish(unknown, mergerecord.Merged, commit), "", nil, true},
		{"finish refused after unknown", finish(unknown, mergerecord.Refused, ""), "", nil, true},
		{"observe valid", confirmed, "", nil, true},
		{"observe wrong command", confirmed, "command", "merge.record", false},
		{"observe service actor", confirmed, "actor_type", "service", false},
		{"observe wrong time", confirmed, "time", oldTime, false},
		{"observe wrong aggregate type", confirmed, "aggregate_type", "merge-intent", false},
		{"observe repository capture", confirmed, "repository", nil, false},
		{"observe idempotency envelope", confirmed, "idempotency", nil, false},
		{"observe extra insert", confirmed, "extra_effect", extraObservation, false},
		{"observe wrong aggregate id", confirmed, "aggregate_id", "MRG-654321", false},
		{"observe wrong embedded id", confirmed, "json.id", "MRG-654321", false},
		{"observe wrong task column", confirmed, "row.task_id", other, false},
		{"observe wrong handoff column", confirmed, "row.handoff_id", oh["id"], false},
		{"observe wrong commit column", confirmed, "row.merge_commit", different, false},
		{"observe other task", confirmed, "both.task_id", other, false},
		{"observe other handoff", confirmed, "both.handoff_id", oh["id"], false},
		{"observe other merge commit", confirmed, "both.merge_commit", different, false},
		{"observe wrong PR", confirmed, "json.pr", oh["pr"], false},
		{"observe wrong repository", confirmed, "json.repository", "other/project", false},
		{"observe wrong PR number", confirmed, "json.number", 99, false},
		{"observe missing base branch", confirmed, "json.base_branch", "", false},
		{"observe malformed head", confirmed, "json.head_sha", "bad", false},
		{"observe malformed merge commit", confirmed, "both.merge_commit", "bad", false},
		{"observe wrong tree", confirmed, "json.head_tree", different, false},
		{"observe malformed merged time", confirmed, "json.merged_at", "yesterday", false},
		{"observe wrong observed time", confirmed, "json.observed_at", oldTime.Format(time.RFC3339), false},
		{"observe missing flag", confirmed, "json.automatic", false, false},
		{"observe wrong attribution", confirmed, "json.attribution", mergerecord.Manual, false},
		{"observe false manual despite confirmation", observe(falseManual), "", nil, false},
		{"observe false unclear despite confirmation", observe(falseUnclear), "", nil, false},
		{"observe pending intent credit", confirmed, "json.intent_id", pending, false},
		{"observe refused intent credit", confirmed, "json.intent_id", refused, false},
		{"observe unknown intent credit", confirmed, "json.intent_id", unknown, false},
		{"observe credit from other handoff", observe(wrongHandoff), "", nil, false},
		{"observe credit from other head", observe(wrongHead), "", nil, false},
		{"observe manual other handoff", observe(manualOther), "", nil, true},
		{"observe manual other head", observe(manualHead), "", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := editMergeAdmission(t, tc.event, tc.field, tc.value)
			if err := journal.DryRunProjectEvent(conn, event); (err == nil) != tc.valid {
				t.Errorf("admission=%v, want valid=%t", err, tc.valid)
			}
		})
	}
	if after := automaticState(t, f.workspace); after != before {
		t.Fatal("dry-run admission changed the ledger projection")
	}
}

func mergeAdmissionEvent(at time.Time, family, command, aggregate, id, table string, values map[string]any) journal.Event {
	return journal.Event{EventSchema: journal.EventSchemaV2, EventType: family, CommandName: command, OccurredAt: at,
		ActorV2:   journal.EventActor{ActorType: "agent", ActorID: "loop", Producer: "fid-standalone", ProvenanceRef: "test"},
		Aggregate: journal.Aggregate{Type: aggregate, ID: id, Sequence: 1},
		Effects:   []journal.Effect{{Op: "insert", Table: table, PK: map[string]any{"id": id}, Values: values}}}
}

func mergeAdmissionJSON(t *testing.T, record any) string {
	t.Helper()
	raw, err := journal.MarshalCanonicalJSON(record)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Each case changes one logical field of a valid event. For identities that
// appear in both the row and record JSON, "both" changes them together so
// admission has to check the underlying hand-off or attempt evidence.
func editMergeAdmission(t *testing.T, event journal.Event, field string, value any) journal.Event {
	t.Helper()
	effect := event.Effects[0]
	effect.Values = maps.Clone(effect.Values)
	event.Effects = []journal.Effect{effect}
	switch field {
	case "":
	case "command":
		event.CommandName = value.(string)
	case "actor_type":
		event.ActorV2.ActorType = value.(string)
	case "actor_id":
		event.ActorV2.ActorID = value.(string)
	case "both_actor":
		event.ActorV2.ActorID = value.(string)
		effect.Values["actor"] = "agent:" + event.ActorV2.ActorID
	case "time":
		event.OccurredAt = value.(time.Time)
	case "both_time":
		event.OccurredAt = value.(time.Time)
		effect.Values["at"] = event.OccurredAt.Format(time.RFC3339)
	case "sequence":
		event.Aggregate.Sequence = value.(int)
	case "aggregate_id":
		event.Aggregate.ID = value.(string)
	case "aggregate_type":
		event.Aggregate.Type = value.(string)
	case "repository":
		event.Repository = &journal.Repository{ProjectID: "project-test"}
	case "idempotency":
		event.Idempotency = &journal.EventIdempotency{Key: "retry", Scope: event.CommandName + ":test", RequestDigest: "sha256:" + strings.Repeat("a", 64)}
	case "extra_effect":
		event.Effects = append(event.Effects, value.(journal.Effect))
	default:
		where, key, _ := strings.Cut(field, ".")
		if where == "row" || where == "both" {
			effect.Values[key] = value
		}
		if where == "json" || where == "both" {
			var record map[string]any
			decoder := json.NewDecoder(strings.NewReader(effect.Values["record_json"].(string)))
			decoder.UseNumber()
			if err := decoder.Decode(&record); err != nil {
				t.Fatal(err)
			}
			if parent, child, nested := strings.Cut(key, "."); nested {
				record[parent].(map[string]any)[child] = value
			} else {
				record[key] = value
			}
			effect.Values["record_json"] = mergeAdmissionJSON(t, record)
		}
	}
	return event
}
