package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/journal"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestFindingDeferralSummary(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		prefix  []string
		summary string
	}{
		{"text", nil, "Retries can accept conflicting work. Check the original request."},
		{"JSON", []string{"--json"}, strings.Repeat("界", 500)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, ids, _ := closureFixture(t)
			for _, withSummary := range []bool{false, true} {
				index := 2
				var want any
				args := append(append([]string{}, tc.prefix...), "finding", "defer")
				if withSummary {
					index = 3
					want = tc.summary
				}
				args = append(args, ids[index], "--actor", "agent:builder", "--title", "Follow up")
				if withSummary {
					args = append(args, "--summary", "  "+tc.summary+"  ")
				}
				count := startEventCount(t, f.workspace)
				got := f.run(args...)
				if got.err != nil {
					t.Fatalf("deferral: %v / %s", got.err, got.stderr)
				}
				if startEventCount(t, f.workspace) != count+1 {
					t.Fatal("deferral must append one Event")
				}
				event := lastCommandJournalEvent(t, f.workspace)
				if event.EventType != "finding.deferred" {
					t.Fatalf("last Event = %s", event.EventType)
				}
				task := event.Effects[0].PK["id"].(string)
				assertDeferredTaskSummary(t, event.Effects[0].Values, want)
				var response map[string]any
				if err := json.Unmarshal([]byte(event.Effects[len(event.Effects)-1].Values["record_json"].(string)), &response); err != nil {
					t.Fatal(err)
				}
				assertDeferredTaskSummary(t, requireObject(t, response, "deferred_task"), want)
				if tc.prefix != nil {
					result, _ := lifecycleResult(t, got, "finding.defer")
					assertDeferredTaskSummary(t, requireObject(t, requireObject(t, result, "response"), "deferred_task"), want)
				} else if !strings.Contains(got.stdout, "Deferred "+ids[index]+" → "+task) || !strings.Contains(got.stdout, `"Follow up"`) {
					t.Fatalf("text deferral receipt = %q", got.stdout)
				}
				assertIssueSummary(t, f.workspace, task, want)
				if tc.prefix == nil && withSummary {
					shown := f.run("show", task)
					if shown.err != nil || !strings.Contains(shown.stdout, tc.summary) {
						t.Fatalf("text show = %q / %v", shown.stdout, shown.err)
					}
				}
			}
			before := snapshotWorkspacePersistence(t, f.workspace)
			if _, err := journal.RebuildWorkspace(f.workspace, fidmigrations.FS); err != nil {
				t.Fatal(err)
			}
			if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
				t.Fatal("rebuild changed the deferrals or their journal")
			}
		})
	}
}

func assertDeferredTaskSummary(t *testing.T, fields map[string]any, want any) {
	t.Helper()
	value, present := fields["summary"]
	if value != want || present != (want != nil) {
		t.Fatalf("deferred summary = %q (present=%t), want %q", value, present, want)
	}
}

func TestFindingDeferralRejectsInvalidSummary(t *testing.T) {
	t.Parallel()
	f, ids, _ := closureFixture(t)
	before := snapshotWorkspacePersistence(t, f.workspace)
	for _, tc := range []struct {
		name, value, rule string
	}{
		{"empty", "", "summary is required"},
		{"blank", " \t ", "summary is required"},
		{"multibyte limit", strings.Repeat("界", 501), "500 characters"},
		{"control", "first\x7fsecond", "control character"},
		{"newline", "first\nsecond", "control character"},
		{"Unicode line separator", "first\u2028second", "line break"},
		{"invalid UTF-8", "bad\xfftext", "valid UTF-8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertSummaryRefusal(t, f.workspace, "finding.defer", tc.rule, []string{
				"--json", "finding", "defer", ids[2], "--actor", "agent:builder", "--title", "Follow up", "--summary", tc.value,
			})
		})
	}
	t.Cleanup(func() {
		if !before.equal(snapshotWorkspacePersistence(t, f.workspace)) {
			t.Error("refused summary changed the journal or projection")
		}
	})
}
