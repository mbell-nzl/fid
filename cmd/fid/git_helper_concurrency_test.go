package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

//nolint:paralleltest // Each fake Git remote helper owns PATH for its subtest.
func TestGitHelpersAllowConcurrentWriters(t *testing.T) {
	for _, row := range []struct{ operation, change string }{
		{"check", ""}, {"handoff", ""}, {"merge", ""}, {"merge", "resolved"},
		{"check", "bytes"}, {"handoff", "index"}, {"merge", "default"}, {"merge", "attributes"}, {"merge", "config"}, {"merge", "ledger"}, {"merge", "lane raised"},
	} {
		t.Run(row.operation+"/"+row.change, func(t *testing.T) {
			operation := row.operation
			var f *statusFixture
			var args []string
			var task string
			path := "coverage.out"
			if operation == "merge" {
				f, task = canonicalReviewFixtureWithLane(t, "standard")
				approveConflictReviews(t, f, task, "standard")
				moveConflictDefault(t, f, true)
				path = "notes.md"
				args = []string{"--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol"}
			} else {
				f = leanCheckFixture(t)
				args = []string{"--json", "check", "lean", "--hold", "HLD-aaaaaa", "--actor", "agent:claude-builder", "--idempotency-key", "helper-check"}
				if operation == "handoff" {
					args = append([]string{"--json"}, handoffArgs("helper-handoff")...)
				}
			}
			probe := installBlockingGitHelper(t, f.workspace)
			attribute, key, driver := "filter=fidprobe", "filter.fidprobe.clean", "git -c protocol.fidprobe.allow=always ls-remote fidprobe::unused; cat"
			if operation == "merge" {
				attribute, key, driver = "merge=fidprobe", "merge.fidprobe.driver", "git -c protocol.fidprobe.allow=always ls-remote fidprobe::unused; exit 1"
				if row.change == "resolved" {
					driver = strings.TrimSuffix(driver, "exit 1") + "exit 0"
				}
			}
			writeBackupTestFile(t, filepath.Join(filepath.Dir(config.LedgerDir(f.workspace)), "info", "attributes"), path+" "+attribute+"\n")
			runGitForTest(t, f.workspace, "config", key, driver)
			if operation != "merge" {
				// Force Git to compare bytes through the identity clean filter.
				future := time.Now().Add(time.Hour)
				if err := os.Chtimes(filepath.Join(f.workspace, path), future, future); err != nil {
					t.Fatal(err)
				}
			}
			done := make(chan commandExecutionResult, 1)
			go func() { done <- f.run(args...) }()
			defer func() { probe.release(); <-done }()
			probe.wait(t)
			if raw, err := os.ReadFile(probe.violation); err == nil {
				t.Fatalf("Git helper ran under journal lock: %s", raw)
			}
			written := make(chan commandExecutionResult, 1)
			go func() {
				if operation == "merge" {
					written <- f.run("--json", "issue", "create", "--kind", "task", "--title", "Independent writer", "--actor", "human:mark", "--idempotency-key", "independent-writer")
				} else {
					written <- f.run("--json", "heartbeat", "--hold", "HLD-aaaaaa", "--actor", "agent:claude-builder")
				}
			}()
			select {
			case result := <-written:
				if result.err != nil {
					t.Fatalf("independent write: %#v", result)
				}
			case <-time.After(5 * time.Second):
				probe.release()
				<-written
				t.Fatal("independent write blocked behind Git helper")
			}

			switch row.change {
			case "bytes":
				writeBackupTestFile(t, filepath.Join(f.workspace, path), "concurrent edit\n")
			case "index":
				runGitForTest(t, f.workspace, "update-index", "--assume-unchanged", path)
			case "default":
				runGitForTest(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
			case "attributes":
				writeBackupTestFile(t, filepath.Join(filepath.Dir(config.LedgerDir(f.workspace)), "info", "attributes"), path+" merge=text\n")
			case "config":
				runGitForTest(t, f.workspace, "config", "merge.fidprobe.driver", "true")
			case "ledger":
				lifecycleResult(t, recordReviewTask(t, f, changesInput("primary"), "concurrent-changes", "human:courier", task), "review.record")
			case "lane raised":
				// Preflight saw Standard work, so it did not query GitHub.
				// A person's lane raise makes confirmation mandatory for the
				// same conflict when the planner re-reads under the lock.
				lifecycleResult(t, f.run("--json", "issue", "update", task, "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "raise-lane"), "issue.update")
			}
			before := startEventCount(t, f.workspace)
			probe.release()
			result := <-done
			done <- result // Keep deferred cleanup safe on every failure path.
			if row.change == "ledger" {
				if result.err != nil || strings.Contains(result.stdout, `"cause":"default-conflict"`) {
					t.Fatalf("stale ledger evidence accepted: %#v", result)
				}
				conn, err := reviewwork.OpenProjection(f.workspace)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = conn.Close() }()
				var conflicts int
				if err := conn.QueryRow(`SELECT count(*) FROM default_conflicts`).Scan(&conflicts); err != nil || conflicts != 0 {
					t.Fatalf("stale default-conflict receipts=%d: %v", conflicts, err)
				}
			} else if row.change == "lane raised" {
				got, event := lifecycleResult(t, result, "next.claim")
				if got["kind"] != "none" || got["rework_unavailable"] != "PR open state was not confirmed before claiming; retry next" || event != nil || startEventCount(t, f.workspace) != before {
					t.Fatalf("claim used unconfirmed PR after the lane raise: %v event=%v", got, event)
				}
				shown, _ := lifecycleResult(t, f.run("--json", "show", task), "issue.show")
				if shown["issue"].(map[string]any)["status"] != "in_review" {
					t.Fatalf("unconfirmed claim changed task: %v", shown)
				}
			} else if row.change != "" && row.change != "resolved" {
				if operation == "merge" {
					if result.err != nil || strings.Contains(result.stdout, `"kind":"rework"`) || !strings.Contains(result.stdout, "changed") {
						t.Fatalf("stale merge evidence accepted: %#v", result)
					}
				} else if result.err == nil || !strings.Contains(result.stderr, "evidence changed; retry") {
					t.Fatalf("stale repository evidence accepted: %#v", result)
				}
				if after := startEventCount(t, f.workspace); after != before {
					t.Fatalf("stale evidence appended events: before=%d, after=%d", before, after)
				}
			} else if result.err != nil || (operation == "merge" && row.change != "resolved" && !strings.Contains(result.stdout, `"kind":"rework"`)) {
				t.Fatalf("helper-backed command: %#v", result)
			}
			if row.change == "resolved" && !strings.Contains(result.stdout, `"kind":"none"`) {
				t.Fatalf("configured merge resolution ignored: %#v", result)
			}
			if raw, err := os.ReadFile(probe.violation); err == nil {
				t.Fatalf("Git recheck invoked a helper under journal lock: %s", raw)
			}
			if operation != "merge" && row.change == "" {
				if err := os.Remove(probe.started); err != nil {
					t.Fatal(err)
				}
				retry := f.run(args...)
				if retry.err != nil || retry.stdout != result.stdout {
					t.Fatalf("keyed retry differs: %#v; original: %#v", retry, result)
				}
				if _, err := os.Stat(probe.started); !os.IsNotExist(err) {
					t.Fatal("keyed retry invoked a Git helper")
				}
			}
		})
	}
}

type blockingGitHelper struct{ started, released, violation string }

func installBlockingGitHelper(t *testing.T, root string) blockingGitHelper {
	t.Helper()
	bin := t.TempDir()
	p := blockingGitHelper{filepath.Join(bin, "started"), filepath.Join(bin, "released"), filepath.Join(bin, "violation")}
	script := "#!/bin/sh\n" +
		"[ ! -d \"$FID_HELPER_LOCK\" ] || printf 'network helper under lock\\n' > \"$FID_HELPER_VIOLATION\"\n" +
		": > \"$FID_HELPER_STARTED\"\n" +
		"while [ ! -f \"$FID_HELPER_RELEASED\" ]; do sleep 0.02; done\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "git-remote-fidprobe"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FID_HELPER_LOCK", filepath.Join(config.LedgerDir(root), "write.lock"))
	t.Setenv("FID_HELPER_STARTED", p.started)
	t.Setenv("FID_HELPER_RELEASED", p.released)
	t.Setenv("FID_HELPER_VIOLATION", p.violation)
	return p
}

func (p blockingGitHelper) release() { _ = os.WriteFile(p.released, nil, 0o600) }

func (p blockingGitHelper) wait(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(p.started); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("Git helper never started")
}
