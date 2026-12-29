package main

import (
	"testing"
	"time"
)

func preApprovalFixture(t *testing.T, scheduling, protected, timing string) (*statusFixture, string, string) {
	t.Helper()
	return preApprovalFixtureWithTaskActor(t, scheduling, protected, timing, "human:mark")
}

func preApprovalFixtureWithTaskActor(t *testing.T, scheduling, protected, timing, taskActor string) (*statusFixture, string, string) {
	t.Helper()
	f := newLifecycleFixture(t)
	f.clock = time.Now
	appendPolicy(t, f.workspace, "\n[epic]\nprotected_paths = "+protected+"\n")
	policyCommit(t, f.workspace)
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", "HEAD")
	identityGit(t, f.workspace, "remote", "set-url", "origin", "https://github.com/example/practice.git")
	e, _ := lifecycleResult(t, f.run("--json", "issue", "create", "--kind", "epic", "--title", "Practice run", "--scheduling", scheduling, "--actor", "human:mark", "--idempotency-key", "epic"), "issue.create")
	epic := e["issue"].(map[string]any)["id"].(string)
	taskArgs := []string{"--json", "issue", "create", "--kind", "task", "--epic", epic, "--title", "Planned work", "--lane", "routine", "--actor", taskActor, "--idempotency-key", "task"}
	if scheduling == "sequential" {
		taskArgs = append(taskArgs, "--sequence", "1")
	}
	created, _ := lifecycleResult(t, f.run(taskArgs...), "issue.create")
	task := created["issue"].(map[string]any)["id"].(string)
	args := []string{"--json", "epic", "validation", "add", epic, "--claim", "Entire result works", "--verifier", "review:code", "--actor", "human:mark", "--idempotency-key", "validation"}
	if timing != "" {
		args = append(args, "--after-landing", timing)
	}
	lifecycleResult(t, f.run(args...), "epic.validation.add")
	return f, epic, task
}
