package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

//nolint:paralleltest // Counts child git starts with a shim on process-wide PATH.
func TestGitStartsStayWithinLimits(t *testing.T) {
	log := installGitStartCounter(t)
	type commandCount struct {
		name   string
		starts int
	}
	counts := make(map[int][]commandCount, 2)
	for _, files := range []int{3, 40} {
		t.Run(fmt.Sprintf("%d-files", files), func(t *testing.T) {
			f, task, hold := gitStartFixture(t, files)
			commands := []struct {
				name, operation string
				limit           int
				run             func() commandExecutionResult
			}{
				{"check", "check.execute", 146, func() commandExecutionResult {
					return f.run("--json", "check", "--hold", hold, "--actor", "human:builder", "--idempotency-key", "check")
				}},
				{"handoff", "task.handoff", 43, func() commandExecutionResult {
					return f.run(append([]string{"--json"}, doneHandoffArgs(hold)...)...)
				}},
				{"review record", "review.record", 8, func() commandExecutionResult {
					return recordReviewTask(t, f, reviewInput(), "review", "human:courier", task)
				}},
				{"status", "project.status", 23, func() commandExecutionResult { return f.run("--json", "status") }},
				{"show", "issue.show", 31, func() commandExecutionResult { return f.run("--json", "show", task) }},
				{"approve", "task.approve", 16, func() commandExecutionResult {
					return approveForTest(f, task, task+"\n", true, "--idempotency-key", "approve")
				}},
			}
			measured := make([]commandCount, 0, len(commands))
			for _, command := range commands {
				writeBackupTestFile(t, log, "")
				result := command.run()
				count := bytes.Count(readWorkspaceFixtureFile(t, log), []byte("\n"))
				t.Logf("%s: %d git starts", command.name, count)
				if count > command.limit {
					t.Errorf("%s started git %d times, limit %d", command.name, count, command.limit)
				}
				if command.name == "approve" {
					approveSuccess(t, result)
				} else {
					lifecycleResult(t, result, command.operation)
				}
				if command.name == "status" && !strings.Contains(result.stdout, task+": approve, then merge") {
					t.Fatalf("status did not show task awaiting approval: %s", result.stdout)
				}
				measured = append(measured, commandCount{command.name, count})
			}
			counts[files] = measured
		})
	}
	if len(counts) != 2 {
		return
	}
	for i, command := range counts[40] {
		if baseline := counts[3][i].starts; command.starts != baseline {
			t.Errorf("%s started git %d times with 40 changed files, want %d as with 3", command.name, command.starts, baseline)
		}
	}
}

func installGitStartCounter(t *testing.T) string {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "starts")
	writeDoneExecutable(t, filepath.Join(dir, "git"), []byte(`#!/bin/sh
printf '.\n' >> "$FID_TEST_GIT_START_LOG" || exit 1
exec "$FID_TEST_REAL_GIT" "$@"
`))
	t.Setenv("FID_TEST_GIT_START_LOG", log)
	t.Setenv("FID_TEST_REAL_GIT", realGit)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func gitStartFixture(t *testing.T, files int) (*statusFixture, string, string) {
	t.Helper()
	f := newJournalStatusFixture(t)
	f.clock = time.Now
	root := f.workspace
	appendPolicy(t, root, "\n[review]\ntest_adequacy=['**/*_test.go']\n[checks.evidence]\nrun=['true']\ntimeout='1m'\n[lanes.assured]\nchecks=['evidence']\nseparate_review=false\n")
	runGitForTest(t, root, "checkout", "-qB", "trunk")
	base := policyCommit(t, root)
	runGitForTest(t, root, "remote", "add", "origin", "https://github.com/mbell-nzl/fid.git")
	runGitForTest(t, root, "update-ref", "refs/remotes/origin/trunk", base)
	runGitForTest(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	runGitForTest(t, root, "checkout", "-qb", "task")
	for i := range files {
		writeBackupTestFile(t, filepath.Join(root, fmt.Sprintf("file_%02d_test.go", i)), "package change\n")
	}
	runGitForTest(t, root, "add", ".")
	runGitForTest(t, root, "-c", "commit.gpgsign=false", "commit", "-qm", "Task change")
	created, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "task", "--title", "Count git starts", "--lane", "assured", "--actor", "human:mark", "--idempotency-key", "task"), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	took, _ := lifecycleResult(t, f.run("--json", "takeover", task, "--actor", "human:builder", "--reason", "Build the task", "--idempotency-key", "takeover"), "task.takeover")
	hold := took["hold_id"].(string)
	lifecycleResult(t, f.run("--json", "start", "--hold", hold, "--actor", "human:builder", "--idempotency-key", "start"), "task.start")
	return f, task, hold
}
