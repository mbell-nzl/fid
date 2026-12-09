package main

import (
	"encoding/json"
	"reflect"
	"strconv"
	"testing"
)

func TestIssueMovePreservesLargeSequence(t *testing.T) {
	t.Parallel()
	if strconv.IntSize < 64 {
		t.Skip("sequences above 2^53 require a 64-bit int")
	}
	for _, sequence := range []string{"9007199254740993", "9223372036854775807"} {
		t.Run(sequence, func(t *testing.T) {
			t.Parallel()
			f := newMoveFixture(t, false)
			from := moveCreate(t, f, "epic", "", "prioritised", "human:mark", 0)
			to := moveCreate(t, f, "epic", "", "sequential", "human:mark", 0)
			task := moveCreate(t, f, "task", from, "", "human:mark", 0)
			args := []string{"--json", "issue", "move", task, "--epic", to, "--sequence", sequence, "--reason", "Order backlog", "--actor", "human:mark", "--idempotency-key", "large-sequence"}
			first := f.run(args...)
			_, event := lifecycleResult(t, first, "issue.move")
			moved := decodeCanonicalResult(t, first.stdout)
			if moved["sequence"] != json.Number(sequence) || moved["replayed"] != false {
				t.Fatalf("move = %v, want exact sequence %s", moved, sequence)
			}
			afterMove := startEventCount(t, f.workspace)
			for _, rebuild := range []bool{false, true} {
				if rebuild {
					if got := f.run("rebuild"); got.err != nil {
						t.Fatal(got)
					}
				}
				retry := f.run(args...)
				_, retryEvent := lifecycleResult(t, retry, "issue.move")
				replayed := decodeCanonicalResult(t, retry.stdout)
				if replayed["sequence"] != json.Number(sequence) || replayed["replayed"] != true || !reflect.DeepEqual(event, retryEvent) {
					t.Fatalf("retry (rebuilt=%t) = %v, %v", rebuild, replayed, retryEvent)
				}
				if got := startEventCount(t, f.workspace); got != afterMove {
					t.Fatalf("retry (rebuilt=%t) appended %d events, want 0", rebuild, got-afterMove)
				}
				get := f.run("--json", "issue", "get", task)
				lifecycleResult(t, get, "issue.get")
				issue := decodeCanonicalResult(t, get.stdout)["issue"].(map[string]any)
				if issue["parent_id"] != to || issue["sequence"] != json.Number(sequence) {
					t.Fatalf("issue (rebuilt=%t) = %v", rebuild, issue)
				}
				shown := f.run("--json", "show", task)
				lifecycleResult(t, shown, "issue.show")
				moves := decodeCanonicalResult(t, shown.stdout)["moves"].([]any)
				if len(moves) != 1 || moves[0].(map[string]any)["sequence"] != json.Number(sequence) {
					t.Fatalf("move history (rebuilt=%t) = %v", rebuild, moves)
				}
			}
		})
	}
}
