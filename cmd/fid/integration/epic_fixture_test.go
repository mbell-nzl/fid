//go:build integration

package integration

import (
	"testing"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

// Completion journeys approve the fixture plan before building or closing it.
// The new epic journey separately exercises the real terminal boundary.
func approveJourneyEpic(t *testing.T, root, epic string) {
	t.Helper()
	_, err := epicwork.Approve(epicwork.Options{WorkspaceRoot: root, MigrationsFS: fidmigrations.FS, EpicID: epic, Actor: "human:mark", Reason: "Approve fixture plan", Confirm: func(epicplan.Plan) (bool, error) { return true, nil }})
	if err != nil {
		t.Fatal(err)
	}
}

func passJourneyValidation(t *testing.T, root, binary, epic, id, reason string, extra ...string) {
	t.Helper()
	args := append([]string{"--json", "epic", "validation", "pass", epic, id, "--actor", "human:mark", "--reason", reason}, extra...)
	stdout, stderr, err := approvalCorpusCommand(t, root, binary, args...)
	if err != nil || stderr != "" {
		t.Fatalf("validation pass: %v stdout=%q stderr=%q", err, stdout, stderr)
	}
	if envelope := p23Envelope(t, stdout); envelope["ok"] != true || envelope["operation"] != "epic.validation.pass" {
		t.Fatalf("validation pass = %v", envelope)
	}
}
