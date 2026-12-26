package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func separateReviewFixture(t *testing.T, off bool) *statusFixture {
	t.Helper()
	return reviewFixtureWith(t, func(f *statusFixture) {
		f.clock = func() time.Time { return statusNow }
		seedPlanSQL(t, f, `UPDATE issues SET lane='assured' WHERE id='FID-9f13aa'`)
		if off {
			setSeparateReviewPolicy(t, f, true)
		}
	})
}

func TestSeparateReviewPresentationAndSelection(t *testing.T) {
	t.Parallel()
	f := separateReviewFixture(t, true)
	shown, _ := lifecycleResult(t, f.run("--json", "show", "FID-9f13aa"), "issue.show")
	if shown["no_separate_review"] != true {
		t.Fatalf("disclosure missing: %v", shown)
	}
	if got := f.run("show", "FID-9f13aa"); got.err != nil || !strings.Contains(got.stdout, "no separate review") {
		t.Fatalf("show=%+v", got)
	}
	approvalDisplayGoldens(t, f, "no-separate-review")
	for _, jsonMode := range []bool{false, true} {
		got := approveForTest(f, "FID-9f13aa", "no\n", true, fmt.Sprintf("--json=%t", jsonMode))
		if got.err != nil || !strings.Contains(got.stderr, "no separate review") || strings.Contains(got.stderr, "separate: missing") {
			t.Fatalf("preview=%+v", got)
		}
		ext := "-text.txt"
		if jsonMode {
			ext = "-json.txt"
		}
		preview := regexp.MustCompile(`\b[0-9a-f]{64}\b`).ReplaceAllString(got.stderr, "<fingerprint>")
		// The interactive prompt ends with a space before the typed answer.
		// Keep fixture lines free of trailing whitespace.
		preview = strings.ReplaceAll(preview, "to approve: \n", "to approve:\n")
		handoffGolden(t, f, "../approval-display/no-separate-review-preview"+ext, preview)
	}
	f.workspace = gittest.AddWorktree(t, f.workspace)
	assertReviewWork(t, selectionNext(t, f, ""), "FID-9f13aa", "primary")
	lifecycleResult(t, recordReview(t, f, reviewInput(), "primary", "human:courier"), "review.record")
	if got := selectionNext(t, f, ""); got["kind"] != "judge" {
		t.Fatalf("approved task needs shadow judge: %v", got)
	}
}
