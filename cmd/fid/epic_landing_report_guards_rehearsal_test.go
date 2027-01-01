//go:build fid_epic_rehearsal

package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/mergework"
)

func TestPreApprovalRehearsalLandingReviewInputGuards(t *testing.T) {
	t.Parallel()
	m, o, b := finishedReviewFixture(t)
	input := rehearsalSubmission(t, o, b, landingReviewInput(epicreview.Primary, "agent:reviewer", "input-limits"))
	raw := encodeTestJSON(t, input)
	file := filepath.Join(t.TempDir(), "review.json")
	writeBackupTestFile(t, file, raw)
	args := []string{"--json", "merge", "epic-landing", m.epic, b.RunID, "--actor", "agent:loop", "--review-input", file}
	refuse := func(want string, extra ...string) {
		t.Helper()
		before := startEventCount(t, m.f.workspace)
		result := m.f.run(append(args, extra...)...)
		if result.err == nil || !strings.Contains(result.stderr, want) || startEventCount(t, m.f.workspace) != before {
			t.Fatalf("want refusal %q without receipt: %+v", want, result)
		}
	}
	for _, extra := range [][]string{{"--pr", "draft"}, {"--head", b.Head}, {"--base", b.Base},
		{"--pr", "draft", "--head", b.Head, "--base", b.Base}} {
		refuse("--review-input cannot be combined with draft collection", extra...)
	}
	// Whitespace is legal JSON, so only the byte limit rejects this input.
	atLimit := raw + strings.Repeat(" ", (1<<20)-len(raw))
	writeBackupTestFile(t, file, atLimit+" ")
	refuse("landing review input exceeds 1 MiB")
	writeBackupTestFile(t, file, atLimit)
	result, _ := lifecycleResult(t, m.f.run(args...), "merge.epic-landing")
	if result["whole_review"].(map[string]any)["next"] != "rollback" {
		t.Fatalf("valid input at the size limit did not record primary: %v", result)
	}
}

func TestPreApprovalRehearsalLandingReportUnverifiedTaskMergeCI(t *testing.T) {
	t.Parallel()
	m := newEpicPermitFixture(t, "assured", "work.go", true, true, true)
	attempt, err := mergework.RecordEpicMergeAttempt(t.Context(), m.options, m.permit(t), m.runner(t))
	if err != nil {
		t.Fatal(err)
	}
	assertMissingMerge := func(outcome string) {
		t.Helper()
		report, _ := lifecycleResult(t, m.f.run("--json", "epic", "report", m.epic), "epic.report")
		reportFact(t, report, "CI BY COMMIT", m.task, attempt.ID, "PR tested tree", outcome)
		reportFact(t, report, "CI BY COMMIT", m.task, "CI evidence missing for", "no matching merge observation")
	}
	assertMissingMerge("awaiting GitHub observation")
	m.remote["pr"].(map[string]any)["state"] = "CLOSED"
	observed, err := mergework.ObserveEpicMerge(t.Context(), m.options, attempt.ID, m.runner(t))
	if err == nil || observed.ID == "" || observed.InEpic || observed.State != "CLOSED" {
		t.Fatalf("closed PR must have a durable unmerged observation: %+v %v", observed, err)
	}
	assertMissingMerge("PR closed without merging")
}
