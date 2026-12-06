package main

import (
	"encoding/json"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
)

func TestIssueCreateTakenSequenceRefusal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		cancelled bool
		json      bool
	}{
		{"active JSON", false, true},
		{"cancelled JSON", true, true},
		{"active human", false, false},
		{"cancelled human", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newStatusFixture(t, 0)
			epic := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
			holder := moveCreate(t, f, "task", epic, "", "human:mark", 6)
			moveCreate(t, f, "task", epic, "", "human:mark", 8)
			if tc.cancelled {
				lifecycleResult(t, f.run("--json", "issue", "transition", holder, "--to", "cancelled", "--actor", "human:mark", "--reason", "No longer needed", "--idempotency-key", "cancel-holder"), "issue.transition")
			}
			before := snapshotWorkspacePersistence(t, f.workspace)
			args := createSequenceTaskArgs(epic, 6, "taken-sequence")
			if tc.json {
				args = append(args, "--json")
			}
			got := f.run(args...)
			if got.err == nil || cli.ExitCode(got.err) != 4 || got.stdout != "" {
				t.Fatalf("taken sequence = %#v, want conflict on stderr with exit 4", got)
			}
			for _, want := range []string{"sequence 6", holder, "next free sequence is 9", "duplicate-entity"} {
				if !strings.Contains(got.stderr, want) {
					t.Fatalf("refusal missing %q: %s", want, got.stderr)
				}
			}
			if strings.Contains(got.stderr, "SQLite") || strings.Contains(got.stderr, "UNIQUE constraint") {
				t.Fatalf("refusal exposes storage error: %s", got.stderr)
			}
			if tc.json {
				assertSequenceConflictJSON(t, got.stderr, epic, holder)
			} else if !strings.Contains(got.stderr, "next: retry with --sequence 9") {
				t.Fatalf("human refusal lacks repair: %s", got.stderr)
			}
			if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
				t.Fatal("refused create changed the journal or projection")
			}
			// A refused request must not consume its key; the suggested repair works.
			args = append(createSequenceTaskArgs(epic, 9, "taken-sequence"), "--json")
			lifecycleResult(t, f.run(args...), "issue.create")
		})
	}
}

func assertSequenceConflictJSON(t *testing.T, output, epic, holder string) {
	t.Helper()
	assertJSONFailureCode(t, output, "issue.create", "duplicate-entity")
	var envelope struct{ Error cli.Failure }
	if err := json.Unmarshal([]byte(output), &envelope); err != nil {
		t.Fatal(err)
	}
	failure := envelope.Error
	wantDetails := map[string]any{"entity_type": "issue", "identity": map[string]any{
		"fields": []any{"parent_id", "sequence"}, "values": []any{epic, "6"},
	}}
	if failure.Category != cli.CategoryConflict || failure.Retryable || failure.Subject == nil || *failure.Subject != (cli.Subject{Type: cli.SubjectIssue, ID: holder}) || !reflect.DeepEqual(failure.Details, wantDetails) {
		t.Fatalf("sequence conflict = %#v, want holder subject and occupied identity %v", failure, wantDetails)
	}
}

func TestIssueCreateSequenceRetryAndEpicScope(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, 0)
	epic := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
	other := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
	moveCreate(t, f, "task", other, "", "human:mark", 6)
	moveCreate(t, f, "task", other, "", "human:mark", 50)
	args := append(createSequenceTaskArgs(epic, 6, "sequence-retry"), "--json")
	created, event := lifecycleResult(t, f.run(args...), "issue.create")
	before := snapshotWorkspacePersistence(t, f.workspace)
	retried, retryEvent := lifecycleResult(t, f.run(args...), "issue.create")
	if retried["replayed"] != true || !reflect.DeepEqual(retried["issue"], created["issue"]) || !reflect.DeepEqual(retryEvent, event) {
		t.Fatalf("retry = %v, %v; want replay of %v, %v", retried, retryEvent, created, event)
	}
	conflict := f.run(append(args, "--title", "Changed request")...)
	assertJSONFailureCode(t, conflict.stderr, "issue.create", "idempotency-conflict")
	if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
		t.Fatal("retry or conflicting key changed the journal or projection")
	}
	got := f.run(append(createSequenceTaskArgs(epic, 6, "new-key"), "--json")...)
	for _, want := range []string{"duplicate-entity", "next free sequence is 7"} {
		if !strings.Contains(got.stderr, want) {
			t.Fatalf("refusal must use only this epic's sequences: %s", got.stderr)
		}
	}
}

func createSequenceTaskArgs(epic string, sequence int, key string) []string {
	return []string{"issue", "create", "--kind", "task", "--title", "Sequenced task", "--epic", epic,
		"--sequence", strconv.Itoa(sequence), "--actor", "human:mark", "--idempotency-key", key}
}

func TestIssueCreateSequenceLimits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		highest int
		next    int
	}{
		{"above exact float integer range", 1<<53 + 1, 0},
		{"maximum integer", math.MaxInt, 0},
		{"below public maximum", math.MaxInt32 - 1, math.MaxInt32},
		{"public maximum", math.MaxInt32, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newStatusFixture(t, 0)
			epic := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
			if tc.next == 0 {
				// issue create's existing flag domain ends at 2^31-1.
				before := snapshotWorkspacePersistence(t, f.workspace)
				got := f.run(append([]string{"--json"}, createSequenceTaskArgs(epic, tc.highest, "out-of-range")...)...)
				assertJSONFailureCode(t, got.stderr, "issue.create", "invalid-argument")
				if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
					t.Fatal("out-of-range create changed persistence")
				}
				return
			}
			holder := moveCreate(t, f, "task", epic, "", "human:mark", 1)
			moveCreate(t, f, "task", epic, "", "human:mark", tc.highest)
			before := snapshotWorkspacePersistence(t, f.workspace)
			got := f.run(append(createSequenceTaskArgs(epic, 1, "taken"), "--json")...)
			assertJSONFailureCode(t, got.stderr, "issue.create", "duplicate-entity")
			for _, want := range []string{holder, "next free sequence is " + strconv.Itoa(tc.next) + `"`} {
				if !strings.Contains(got.stderr, want) {
					t.Fatalf("refusal missing %q: %s", want, got.stderr)
				}
			}
			if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
				t.Fatal("refused create changed persistence")
			}
			lifecycleResult(t, f.run(append(createSequenceTaskArgs(epic, tc.next, "taken"), "--json")...), "issue.create")
		})
	}
}
