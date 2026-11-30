package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/approvalwork"
	"github.com/mbell-nzl/fid/internal/reviewwork"
	"github.com/mbell-nzl/fid/internal/waiverwork"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestDecisionsConfirmWithoutLockAndRecheck(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"approve", "waive"} {
		for _, changed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/changed=%t", action, changed), func(t *testing.T) {
				t.Parallel()
				f := reviewFixture(t)
				f.clock = time.Now
				task := "FID-9f13aa"
				confirms := 0
				confirm := func() (bool, error) {
					confirms++
					// This independent command must finish while the person is deciding.
					got := f.run("--json", "issue", "create", "--kind", "task", "--title", "Concurrent writer", "--actor", "human:planner", "--idempotency-key", "writer")
					if got.err != nil {
						return false, fmt.Errorf("write during prompt: %v %s", got.err, got.stderr)
					}
					if changed {
						// A new hand-off changes what both prompts describe.
						lifecycleResult(t, recordReview(t, f, changesInput("primary"), "changes", "human:courier"), "review.record")
						lifecycleResult(t, f.run("--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"), "next.claim")
						reviewHandoff(t, f, "concurrent-handoff")
					}
					return true, nil
				}
				record := func() (string, error) {
					if action == "approve" {
						r, err := approvalwork.Record(approvalwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, TaskID: task, Actor: "human:mark", Reason: "Reviewed", IdempotencyKey: "decision", Confirm: func(approvalwork.Preview) (bool, error) { return confirm() }})
						return r.EventID, err
					}
					r, err := waiverwork.Record(waiverwork.Options{WorkspaceRoot: f.workspace, MigrationsFS: fidmigrations.FS, TaskID: task, Actor: "human:mark", Reason: "Reviewed", Lane: "routine", IdempotencyKey: "decision", Confirm: func(waiverwork.Preview) (bool, error) { return confirm() }})
					return r.EventID, err
				}
				event, err := record()
				if changed {
					if err == nil || !strings.Contains(err.Error(), "changed") || !strings.Contains(err.Error(), "retry") {
						t.Fatalf("changed preview: %v", err)
					}
					conn, err := reviewwork.OpenProjection(f.workspace)
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = conn.Close() }()
					var n int
					if err := conn.QueryRow(`SELECT count(*) FROM person_decisions WHERE kind IN ('approve','waive')`).Scan(&n); err != nil || n != 0 {
						t.Fatalf("decisions=%d: %v", n, err)
					}
					return
				}
				if err != nil || event == "" {
					t.Fatalf("unchanged preview: %v", err)
				}
				again, err := record()
				if err != nil || again != event || confirms != 1 {
					t.Fatalf("keyed retry: %s %v; confirmations=%d", again, err, confirms)
				}
			})
		}
	}
}
