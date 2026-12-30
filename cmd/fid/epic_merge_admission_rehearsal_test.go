//go:build fid_epic_rehearsal

package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/journal"
	"github.com/mbell-nzl/fid/internal/mergework"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

func TestPreApprovalRehearsalEpicTaskMergeAdmission(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	permit := m.permit(t)
	conn, err := reviewwork.OpenProjection(m.f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	at := m.f.clock().UTC().Truncate(time.Second)
	original := epicmerge.Attempt{ID: "EMA-dry-run", Attribution: epicmerge.Attribution, Method: "merge", At: at.Format(time.RFC3339), Permit: permit}
	for _, tc := range []struct {
		name   string
		change func(*epicmerge.Attempt)
	}{
		{"valid", nil},
		{"wrong approval", func(a *epicmerge.Attempt) { a.Permit.ApprovalID = "EPR-other" }},
		{"individual approval attribution", func(a *epicmerge.Attempt) { a.Attribution = "approved" }},
		{"squash method", func(a *epicmerge.Attempt) { a.Method = "squash" }},
		{"wrong hand-off", func(a *epicmerge.Attempt) { a.Permit.Request.HandoffID = "HOF-other" }},
		{"missing checks", func(a *epicmerge.Attempt) { a.Permit.CheckIDs = nil }},
		{"missing separate review", func(a *epicmerge.Attempt) {
			a.Permit.ReviewIDs = []string{a.Permit.ReviewIDs[0], a.Permit.ReviewIDs[2]}
		}},
		{"missing CI attempt", func(a *epicmerge.Attempt) { a.Permit.CI.Attempt = 0 }},
		{"missing default CI", func(a *epicmerge.Attempt) { a.Permit.DefaultCI = nil }},
		{"protected path", func(a *epicmerge.Attempt) { a.Permit.TargetBlockedPaths = []string{"work.go"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := original
			if tc.change != nil {
				tc.change(&a)
			}
			effect, err := journal.EpicMergeAttemptEffect(a)
			if err != nil {
				t.Fatal(err)
			}
			event := mergeAdmissionEvent(at, journal.EpicMergeAttemptFamily, journal.EpicMergeAttemptFamily, "epic-merge-attempt", a.ID, effect.Table, effect.Values)
			if err := journal.DryRunProjectEvent(conn, event); (err == nil) != (tc.change == nil) {
				t.Fatalf("attempt admission: %v", err)
			}
		})
	}
	attempt, err := mergework.RecordEpicMergeAttempt(context.Background(), m.options, permit, m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	at, err = time.Parse(time.RFC3339, attempt.At)
	if err != nil {
		t.Fatal(err)
	}
	observed := epicmerge.Observation{ID: "EMO-dry-run", AttemptID: attempt.ID, Actor: "agent:loop", At: at.Format(time.RFC3339), PR: permit.Request.PR, Repository: permit.Repository, State: "MERGED", Branch: permit.Request.Target.Branch, Head: permit.Request.Head, Commit: github.CommitFacts{SHA: practiceMergedCommit, Tree: permit.Tree, Parents: []string{permit.Request.Base, permit.Request.Head}}, TargetTip: practiceMergedCommit, MergedAt: at.Format(time.RFC3339)}
	for _, tc := range []struct {
		name   string
		change func(*journal.Event, *epicmerge.Observation)
	}{
		{"valid", nil},
		{"wrong parents", func(_ *journal.Event, o *epicmerge.Observation) {
			o.Commit.Parents = []string{permit.Request.Head, permit.Request.Base}
		}},
		{"wrong tree", func(_ *journal.Event, o *epicmerge.Observation) { o.Commit.Tree = permit.Request.Head }},
		{"closed with merge facts", func(_ *journal.Event, o *epicmerge.Observation) { o.State = "CLOSED" }},
		{"open with merge facts", func(_ *journal.Event, o *epicmerge.Observation) { o.State = "OPEN" }},
		{"wrong target", func(_ *journal.Event, o *epicmerge.Observation) { o.Branch = "trunk" }},
		{"preceding merge", func(_ *journal.Event, o *epicmerge.Observation) {
			o.MergedAt = at.Add(-time.Second).Format(time.RFC3339)
		}},
		{"cross repository", func(_ *journal.Event, o *epicmerge.Observation) { o.CrossRepository = true }},
		{"missing release", func(e *journal.Event, _ *epicmerge.Observation) { e.Effects = e.Effects[:2] }},
		{"missing state move", func(e *journal.Event, _ *epicmerge.Observation) { e.Effects = e.Effects[:1] }},
		{"release another hold", func(e *journal.Event, _ *epicmerge.Observation) { e.Effects[2].PK["id"] = "HLD-other" }},
		{"counting without attempt", func(e *journal.Event, o *epicmerge.Observation) {
			o.AttemptID = "EMA-other"
			e.Effects[0].Values["attempt_id"] = o.AttemptID
		}},
		{"human attribution", func(e *journal.Event, o *epicmerge.Observation) {
			e.ActorV2.ActorType = "human"
			o.Actor = "human:loop"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := observed
			effects, err := journal.EpicMergeObservationEffects(conn, attempt, &o)
			if err != nil || !o.InEpic {
				t.Fatalf("valid observation effects: %v", err)
			}
			event := mergeAdmissionEvent(at, journal.EpicMergeObservationFamily, journal.EpicMergeObservationFamily, "epic-merge-observation", o.ID, effects[0].Table, effects[0].Values)
			event.Effects = effects
			if tc.change != nil {
				tc.change(&event, &o)
				event.Effects[0].Values["record_json"] = mergeAdmissionJSON(t, o)
			}
			if err := journal.DryRunProjectEvent(conn, event); (err == nil) != (tc.change == nil) {
				t.Fatalf("observation admission: %v", err)
			}
		})
	}
	for _, field := range []string{"cross_repository", "in_epic", "commit", "state"} {
		o := observed
		effects, err := journal.EpicMergeObservationEffects(conn, attempt, &o)
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]any
		if err := json.Unmarshal([]byte(effects[0].Values["record_json"].(string)), &raw); err != nil {
			t.Fatal(err)
		}
		delete(raw, field)
		effects[0].Values["record_json"] = mergeAdmissionJSON(t, raw)
		event := mergeAdmissionEvent(at, journal.EpicMergeObservationFamily, journal.EpicMergeObservationFamily, "epic-merge-observation", o.ID, effects[0].Table, effects[0].Values)
		event.Effects = effects
		if err := journal.DryRunProjectEvent(conn, event); err == nil {
			t.Fatalf("admitted observation missing %s", field)
		}
	}
	assertEpicTaskState(t, m.f.workspace, m.task, "in_review")
}
