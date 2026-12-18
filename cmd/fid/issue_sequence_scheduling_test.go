package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
)

func TestIssueCreateForbiddenSequence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		inEpic   bool
		jsonMode bool
		sequence int
	}{
		{"prioritised JSON", true, true, 1},
		{"prioritised text", true, false, 1},
		{"outside epic JSON", false, true, 4},
		{"outside epic text", false, false, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newMoveFixture(t, false)
			epic := ""
			why := "a task outside an epic has no sequence"
			next := "drop --sequence or add --epic <sequential-epic>"
			if tc.inEpic {
				epic = moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
				why = "a task under prioritised epic " + epic + " takes a priority, not a sequence"
				next = "drop --sequence"
			}
			args := []string{"issue", "create", "--kind", "task", "--title", "CLI polish",
				"--priority", "2", "--lane", "standard", "--actor", "agent:orchestrator", "--idempotency-key", "forbidden-sequence"}
			if epic != "" {
				args = append(args, "--epic", epic)
			}
			if tc.jsonMode {
				args = append(args, "--json")
			}
			before := snapshotWorkspacePersistence(t, f.workspace)
			got := f.run(append(args, "--sequence", strconv.Itoa(tc.sequence))...)
			assertForbiddenSequence(t, got, "issue.create", tc.jsonMode, tc.sequence, why, next)
			if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
				t.Fatal("refused create changed the journal or projection")
			}
			// The suggested repair succeeds with the refused request's key.
			lifecycleResult(t, f.run(append(args, "--json")...), "issue.create")
		})
	}
}

func TestIssueMoveForbiddenSequence(t *testing.T) {
	t.Parallel()
	for _, jsonMode := range []bool{false, true} {
		t.Run(strconv.FormatBool(jsonMode), func(t *testing.T) {
			t.Parallel()
			f := newMoveFixture(t, false)
			from := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
			to := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
			task := moveCreate(t, f, "task", from, "", "human:mark", 1)
			args := []string{"issue", "move", task, "--epic", to, "--reason", "Prioritise backlog",
				"--actor", "human:mark", "--idempotency-key", "forbidden-sequence"}
			if jsonMode {
				args = append(args, "--json")
			}
			before := snapshotWorkspacePersistence(t, f.workspace)
			got := f.run(append(args, "--sequence", "7")...)
			why := "a task under prioritised epic " + to + " takes a priority, not a sequence"
			assertForbiddenSequence(t, got, "issue.move", jsonMode, 7, why, "drop --sequence")
			if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
				t.Fatal("refused move changed the journal or projection")
			}
			moved, _ := lifecycleResult(t, f.run(append(args, "--json")...), "issue.move")
			if moved["to_epic"] != to || moved["sequence"] != nil {
				t.Fatalf("repaired move = %v, want target epic and cleared sequence", moved)
			}
		})
	}
}

func TestIssueMoveForbiddenSequenceKeepsAuthority(t *testing.T) {
	t.Parallel()
	for _, actor := range []string{"agent:builder", "agent:orchestrator", "service:ci"} {
		t.Run(actor, func(t *testing.T) {
			t.Parallel()
			f := newMoveFixture(t, true)
			from := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
			to := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
			task := moveCreate(t, f, "task", from, "", "human:mark", 1)
			before := snapshotWorkspacePersistence(t, f.workspace)
			got := f.run("--json", "issue", "move", task, "--epic", to, "--sequence", "7", "--reason", "Prioritise backlog", "--actor", actor)
			assertJSONFailureCode(t, got.stderr, "issue.move", "authority-denied")
			if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
				t.Fatal("unauthorised move changed the journal or projection")
			}
		})
	}
}

func assertForbiddenSequence(t *testing.T, got commandExecutionResult, operation string, jsonMode bool, sequence int, why, next string) {
	t.Helper()
	if got.err == nil || cli.ExitCode(got.err) != 2 || got.stdout != "" {
		t.Fatalf("forbidden sequence = %#v, want invalid input on stderr with exit 2", got)
	}
	text := got.stderr
	if !jsonMode {
		text = strings.Join(strings.Fields(text), " ")
	}
	for _, want := range []string{"sequence " + strconv.Itoa(sequence), why, next, "invalid-argument"} {
		if !strings.Contains(text, want) {
			t.Fatalf("refusal missing %q: %s", want, got.stderr)
		}
	}
	if jsonMode {
		assertJSONFailureCode(t, got.stderr, operation, "invalid-argument")
		var envelope struct{ Error cli.Failure }
		if err := json.Unmarshal([]byte(got.stderr), &envelope); err != nil {
			t.Fatal(err)
		}
		failure := envelope.Error
		wantDetails := map[string]any{"argument": "sequence", "value": strconv.Itoa(sequence), "allowed": []any{"sequence only for tasks under a sequential epic"}}
		wantMessage := fmt.Sprintf("sequence %d is invalid: %s; %s", sequence, why, next)
		if failure.Category != cli.CategoryInvalidInput || failure.Retryable || failure.Subject != nil || !reflect.DeepEqual(failure.Details, wantDetails) || failure.Message != wantMessage {
			t.Fatalf("forbidden sequence failure = %#v", failure)
		}
	} else {
		want := houseFailureText(fmt.Sprintf("error: sequence %d is invalid: %s; %s\nreason: invalid-argument; argument=sequence, allowed=sequence only for tasks under a sequential epic\n", sequence, why, next))
		if got.stderr != want {
			t.Fatalf("text refusal = %q, want %q", got.stderr, want)
		}
	}
}
