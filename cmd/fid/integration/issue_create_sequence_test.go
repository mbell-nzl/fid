//go:build integration

package integration

import (
	"bytes"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func issueCreateMissingSequencePair(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		occupied []int
		next     int
	}{
		{"empty epic", nil, 1},
		{"append after last", []int{3, 7}, 8},
		{"gap at sequence limit", []int{1, math.MaxInt32}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, binary := gittest.NewWorkspace(t), integrationFIDBinary(t)
			p21Run(t, binary, root, "--json", "init", "--prefix", "P24")
			epic := p21Run(t, binary, root, "--json", "issue", "create", "--kind", "epic", "--title", "Sequential parent",
				"--scheduling", "sequential", "--actor", "human:mark", "--idempotency-key", "epic")
			epicID := p21PathString(t, epic, "result", "issue", "id")
			task := []string{"issue", "create", "--kind", "task", "--title", "Child", "--epic", epicID, "--actor", "human:mark"}
			for _, sequence := range tc.occupied {
				position := strconv.Itoa(sequence)
				setup := append([]string{"--json"}, task...)
				p21Run(t, binary, root, append(setup, "--sequence", position, "--idempotency-key", position)...)
			}
			args := append(task, "--idempotency-key", "refused-create")
			beforeJournal, beforeProjection := p21JournalBytes(t, root), p22FaultProjection(t, root)
			assertMissingSequencePair(t, root, binary, epicID, strconv.Itoa(tc.next), args)
			if !bytes.Equal(beforeJournal, p21JournalBytes(t, root)) {
				t.Fatal("refused create changed the journal")
			}
			p23PortableAssertRows(t, "refused create", beforeProjection, p22FaultProjection(t, root))

			repaired := append([]string{"--json"}, args...)
			p21Run(t, binary, root, append(repaired, "--sequence", strconv.Itoa(tc.next))...)
		})
	}
}

func assertMissingSequencePair(t *testing.T, root, binary, epicID, next string, args []string) {
	t.Helper()
	stdout, stderr, err := closureRunCommand(root, binary, append([]string{"--json"}, args...)...)
	if err == nil || processExitCode(t, err) != 2 || stdout != "" {
		t.Fatalf("JSON missing sequence = %v, stdout %q, stderr %q; want exit 2 on stderr", err, stdout, stderr)
	}
	payload := p23Envelope(t, stderr)
	message := "epic " + epicID + " runs in sequence and requires --sequence"
	want := map[string]any{
		"code": "missing-sequence", "category": "invalid-input", "retryable": false, "subject": nil,
		"message": message, "details": map[string]any{"argument": "sequence"},
	}
	if payload["operation"] != "issue.create" || payload["ok"] != false || payload["event"] != nil || !reflect.DeepEqual(payload["error"], want) {
		t.Fatalf("JSON missing sequence = %s; want issue.create refusal with error %v", stderr, want)
	}
	stdout, stderr, err = closureRunCommand(root, binary, args...)
	if err == nil || processExitCode(t, err) != 2 || stdout != "" {
		t.Fatalf("human missing sequence = %v, stdout %q, stderr %q; want exit 2 on stderr", err, stdout, stderr)
	}
	for _, want := range []string{message, "reason: missing-sequence; argument=sequence", "  → retry with --sequence " + next + "\n"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("human refusal missing %q: %s", want, stderr)
		}
	}
}
